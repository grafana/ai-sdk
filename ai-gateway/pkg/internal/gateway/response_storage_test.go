package gateway

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIResponseStorage_FallbackKeepsCredentialSource(t *testing.T) {
	type attempt struct {
		Authorization string
		Store         *bool
	}
	var mu sync.Mutex
	var attempts []attempt
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct{ Store *bool }
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&wire)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		auth := r.Header.Get("Authorization")
		mu.Lock()
		attempts = append(attempts, attempt{auth, wire.Store})
		mu.Unlock()
		switch auth {
		case "Bearer operator-primary", "Bearer caller-primary":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "Bearer operator-fallback", "Bearer caller-fallback":
			writeOpenAIEndpointResponse(w)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	upstream.StartTLS()
	t.Cleanup(upstream.Close)
	endpoint := upstream.URL + "/v1"
	operatorCatalog := fmt.Sprintf(`providers:
  first: {type: openai, apiKeyEnv: OPENAI_FIRST, baseURL: %q}
  second: {type: openai, apiKeyEnv: OPENAI_SECOND, baseURL: %q}
models:
  public:
    name: Public
    primary: {provider: first, model: gpt-4.1}
    fallback: [{provider: second, model: gpt-4.1}]
`, endpoint, endpoint)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG":    operatorCatalog,
		"GF_PLUGIN_CUSTOM_ENDPOINTS": endpoint,
		"OPENAI_FIRST":               "operator-primary",
		"OPENAI_SECOND":              "operator-fallback",
	}})
	configured := accessToken(h.serviceToken(t, testInternalService))
	byok := bearer(h.host.AddServiceAccount("byok-storage-fallback", testNamespace))
	accounts := fmt.Sprintf(`"byok":{"openai":[{"apiKey":"caller-primary","baseURL":%q},{"apiKey":"caller-fallback","baseURL":%q}]}`, endpoint, endpoint)
	for _, tc := range []struct {
		name, model, body string
		auth              credential
		status            int
		want              []attempt
	}{
		{"operator chain", "public", unaryBody, configured, http.StatusOK, []attempt{{"Bearer operator-primary", new(false)}, {"Bearer operator-fallback", new(false)}}},
		{"request account chain", "openai/gpt-4.1", `{"prompt":[],"providerOptions":{"openai":{"store":true},"gateway":{` + accounts + `}}}`, byok, http.StatusOK, []attempt{{"Bearer caller-primary", new(true)}, {"Bearer caller-fallback", new(true)}}},
		{"operator cannot fall back to request accounts", "public", `{"prompt":[],"providerOptions":{"gateway":{"models":["openai/gpt-4.1"],` + accounts + `}}}`, configured, http.StatusBadRequest, nil},
		{"request accounts cannot fall back to operator model", "openai/gpt-4.1", `{"prompt":[],"providerOptions":{"openai":{"store":true},"gateway":{"models":["public"],` + accounts + `}}}`, byok, http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), tc.model, tc.body, false, tc.auth))
			mu.Lock()
			observed := attempts
			attempts = nil
			mu.Unlock()
			assert.Equal(t, tc.status, status, body)
			assert.Equal(t, tc.want, observed)
		})
	}
}

func TestOpenAIResponseStorage_ByCredentialSourceAndRoute(t *testing.T) {
	type upstreamRequest struct {
		Store        *bool
		Instructions string
	}
	var mu sync.Mutex
	var requests []upstreamRequest
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/responses", r.URL.Path)
		var body upstreamRequest
		if assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			mu.Lock()
			requests = append(requests, body)
			mu.Unlock()
		}
		writeOpenAIEndpointResponse(w)
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	upstream.StartTLS()
	t.Cleanup(upstream.Close)

	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG":    fmt.Sprintf(openAIEndpointCatalog, upstream.URL+"/v1"),
		"GF_PLUGIN_CUSTOM_ENDPOINTS": upstream.URL + "/v1",
		"OPENAI_SECRET":              endpointCatalogKey,
	}})
	catalog := endpointCatalog(t, map[string]any{"responses": map[string]any{"type": "openai", "baseURL": upstream.URL + "/v1"}},
		map[string]any{"public": map[string]any{"name": "Public", "primary": target("responses", "gpt-4.1")}})
	h.saveCatalog(t, http.MethodPost, catalog)
	for _, caller := range []struct {
		name, model string
		auth        credential
		url         func(string) string
	}{
		{"configured", "public", accessToken(h.serviceToken(t, testInternalService)), h.url},
		{"BYOK", "openai/gpt-4.1", bearer(h.host.AddServiceAccount("byok-storage", testNamespace)), h.url},
		{"saved catalog", "public", bearer(h.host.AddServiceAccount("catalog-storage", testNamespace)), h.catalogURL},
	} {
		t.Run(caller.name, func(t *testing.T) {
			for _, route := range []string{"language-model", "v1/chat/completions", "v1/messages", "v1/responses"} {
				for _, store := range []string{"omitted", "false", "true"} {
					t.Run(route+"/"+store, func(t *testing.T) {
						status, param, outbound := http.StatusOK, `null`, "false"
						storeJSON := ""
						if store != "omitted" {
							storeJSON = `,"store":` + store
						}
						var request *http.Request
						switch route {
						case "language-model":
							options := `"openai":{"instructions":"keep me"` + storeJSON + `}`
							if caller.name == "BYOK" {
								options += fmt.Sprintf(`,"gateway":{"byok":{"openai":[{"apiKey":"request-key","baseURL":%q}]}}`, upstream.URL+"/v1")
							}
							request = catalogLanguageRequest(t, caller.url(route), caller.model, `{"prompt":[],"providerOptions":{`+options+`}}`, false, caller.auth)
							if caller.name != "configured" {
								outbound = store
							} else if store == "true" {
								status, param = http.StatusBadRequest, `"store"`
							}
						case "v1/chat/completions":
							request = chatRequest(t, caller.url(route), fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]%s}`, caller.model, storeJSON), caller.auth)
							if store == "true" {
								status, param = http.StatusBadRequest, `"store"`
							}
						case "v1/messages":
							// The Messages translator already sends store:false for OpenAI, including saved catalogs.
							request = chatRequest(t, caller.url(route), fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"max_tokens":16%s}`, caller.model, storeJSON), caller.auth)
						case "v1/responses":
							request = chatRequest(t, caller.url(route), fmt.Sprintf(`{"model":%q,"input":"hi"%s}`, caller.model, storeJSON), caller.auth)
							if store != "false" {
								status, param = http.StatusBadRequest, `"store"`
							}
						}
						if caller.name == "BYOK" && route != "language-model" {
							status = http.StatusBadRequest
						}
						gotStatus, body := do(t, request)
						mu.Lock()
						gotRequests := requests
						requests = nil
						mu.Unlock()
						assert.Equal(t, status, gotStatus, body)
						if status == http.StatusOK {
							require.Len(t, gotRequests, 1, body)
							sent := gotRequests[0]
							if route == "language-model" {
								assert.Equal(t, "keep me", sent.Instructions)
							}
							if outbound == "omitted" {
								assert.Nil(t, sent.Store)
							} else {
								require.NotNil(t, sent.Store, "provider request omitted store")
								assert.Equal(t, outbound == "true", *sent.Store)
							}
						} else {
							assert.Empty(t, gotRequests, body)
							if route != "v1/messages" {
								var envelope struct {
									Error struct{ Param json.RawMessage }
								}
								require.NoError(t, json.Unmarshal([]byte(body), &envelope))
								assert.JSONEq(t, param, string(envelope.Error.Param))
							}
						}
					})
				}
			}
		})
	}
}
