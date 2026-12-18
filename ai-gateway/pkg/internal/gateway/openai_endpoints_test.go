package gateway

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const openAIEndpointCatalog = `providers:
  responses: {type: openai, apiKeyEnv: OPENAI_SECRET, baseURL: %q}
models:
  public:
    name: Public
    primary: {provider: responses, model: gpt-4.1}
`

func TestOperatorCatalog_OpenAIHTTPS(t *testing.T) {
	var requests atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		assert.Equal(t, "/v1/responses", req.URL.Path)
		assert.Equal(t, "Bearer "+endpointCatalogKey, req.Header.Get("Authorization"))
		writeOpenAIEndpointResponse(w)
	})
	plain := httptest.NewServer(handler)
	t.Cleanup(plain.Close)
	trusted := httptest.NewUnstartedServer(handler)
	trusted.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	trusted.StartTLS()
	t.Cleanup(trusted.Close)
	untrusted := httptest.NewTLSServer(handler)
	t.Cleanup(untrusted.Close)

	for _, mode := range []platformhost.Topology{platformhost.TopologySelfHosted, platformhost.TopologyCloud} {
		t.Run(string(mode)+" requires HTTPS at startup", func(t *testing.T) {
			env := map[string]string{
				"GF_PLUGIN_ACCESS_MODE":      string(mode),
				"GF_PLUGIN_MODEL_CATALOG":    fmt.Sprintf(openAIEndpointCatalog, plain.URL+"/v1"),
				"GF_PLUGIN_CUSTOM_ENDPOINTS": plain.URL + "/v1",
			}
			settings, err := config.ParseSettings(lookup(env))
			require.NoError(t, err)
			_, _, err = operatorCatalog(settings, func(key string) (string, bool) {
				t.Errorf("unexpected secret lookup for %q", key)
				return endpointCatalogKey, true
			})
			require.ErrorContains(t, err, "providers.responses.baseURL must use HTTPS")
			assert.NotContains(t, err.Error(), plain.URL)
			assert.Zero(t, requests.Load())
		})
	}

	for _, tc := range []struct {
		name    string
		server  *httptest.Server
		trusted bool
	}{
		{name: "untrusted TLS", server: untrusted},
		{name: "trusted TLS without an allowlist entry", server: trusted, trusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: map[string]string{
				"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(openAIEndpointCatalog, tc.server.URL+"/v1"),
				"OPENAI_SECRET":           endpointCatalogKey,
			}})
			before := requests.Load()
			auth := bearer(h.host.AddServiceAccount("openai-endpoint", testNamespace))
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "public", unaryBody, false, auth))
			assert.NotContains(t, body, endpointCatalogKey)
			if tc.trusted {
				assert.Equal(t, http.StatusOK, status, body)
				assert.Contains(t, body, "trusted openai")
				assert.Equal(t, before+1, requests.Load())
			} else {
				assert.Equal(t, http.StatusBadGateway, status, body)
				var failure struct {
					Error json.RawMessage `json:"error"`
				}
				require.NoError(t, json.Unmarshal([]byte(body), &failure))
				assert.JSONEq(t, `{"message":"upstream failure","type":"internal_server_error","param":null,"code":"upstream_error"}`, string(failure.Error))
				assert.Equal(t, before, requests.Load())
			}
		})
	}
}

func TestNativeOpenAI_CustomEndpointPolicy(t *testing.T) {
	keys := make(chan string, 4)
	var plainCalls atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { plainCalls.Add(1) }))
	t.Cleanup(plain.Close)
	trusted := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		keys <- req.Header.Get("Authorization")
		assert.Equal(t, "/team/v1/responses", req.URL.Path)
		writeOpenAIEndpointResponse(w)
	}))
	trusted.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	trusted.StartTLS()
	t.Cleanup(trusted.Close)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_CUSTOM_ENDPOINTS": trusted.URL + "/team/v1," + plain.URL + "/v1",
	}})
	catalog := func(baseURL string) string {
		return endpointCatalog(t, map[string]any{"responses": map[string]any{"type": "openai", "baseURL": baseURL}},
			map[string]any{"public": map[string]any{"name": "Public", "primary": target("responses", "gpt-4.1")}})
	}
	h.saveCatalog(t, http.MethodPost, catalog(trusted.URL+"/team/v1"))
	auth := bearer(h.host.AddServiceAccount("custom-openai", testNamespace))
	code, body := do(t, catalogLanguageRequest(t, h.catalogURL("language-model"), "public", unaryBody, false, auth))
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, "trusted openai")
	require.Len(t, keys, 1)
	assert.Equal(t, "Bearer "+endpointCatalogKey, <-keys)

	code, body = sendObject(t, context.Background(), http.MethodPut, catalogURL(h.server.URL, testCatalogName), h.serviceToken(t, testInternalService), catalog(plain.URL+"/v1"))
	assert.Equal(t, http.StatusBadRequest, code, body)
	assert.Contains(t, body, "providers.responses.baseURL must use HTTPS")
	assert.NotContains(t, body, plain.URL)

	const byokKey = "sentinel-request-openai-key"
	byok := func(selector, baseURL string) (int, string) {
		payload, err := json.Marshal(map[string]any{
			"prompt": []any{}, "providerOptions": map[string]any{"gateway": map[string]any{"byok": map[string]any{
				"anthropic": []any{map[string]any{"apiKey": "sentinel-unused-anthropic-key"}},
				"openai":    []any{map[string]any{"apiKey": byokKey, "baseURL": baseURL}},
			}}},
		})
		require.NoError(t, err)
		return do(t, catalogLanguageRequest(t, h.url("language-model"), selector, string(payload), false, auth))
	}
	code, body = byok("openai/gpt-4.1", trusted.URL+"/team/v1")
	require.Equal(t, http.StatusOK, code, body)
	require.Len(t, keys, 1)
	assert.Equal(t, "Bearer "+byokKey, <-keys)
	for _, selector := range []string{"openai/gpt-4.1", "anthropic/claude-request"} {
		code, body = byok(selector, plain.URL+"/v1")
		assert.Equal(t, http.StatusBadRequest, code, body)
		assert.Contains(t, body, byokCredentialsError)
		assert.NotContains(t, body, plain.URL)
		assert.NotContains(t, body, byokKey)
	}
	assert.Zero(t, plainCalls.Load())
	assert.Empty(t, keys)
	assert.Zero(t, h.anthropic.requests.Load())
}

func TestOpenAIStreamErrors_ThroughMountedRoutes(t *testing.T) {
	const prelude = `data: {"type":"response.output_item.added","sequence_number":0,"output_index":0,"item":{"id":"msg_test","type":"message","role":"assistant","status":"in_progress","content":[]}}

data: {"type":"response.output_text.delta","sequence_number":1,"output_index":0,"item_id":"msg_test","delta":"hello"}

data: {"type":"response.output_item.done","sequence_number":2,"output_index":0,"item":{"id":"msg_test","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello","annotations":[]}]}}

`
	for _, tc := range []struct {
		name, frame string
		respond     func(t *testing.T, h *harness, auth credential) (int, string)
		verify      func(t *testing.T, body string)
	}{
		{
			name:  "Responses gives the native error precedence over the incomplete finish",
			frame: `{"type":"response.failed","sequence_number":3,"response":{"error":{"message":"","code":"429"},"incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":7,"output_tokens":2}}}`,
			respond: func(t *testing.T, h *harness, auth credential) (int, string) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url("v1/responses"), strings.NewReader(`{"model":"public","input":"hi","store":false,"stream":true}`))
				require.NoError(t, err)
				req.Header.Set("Content-Type", "application/json")
				auth(req)
				return do(t, req)
			},
			verify: func(t *testing.T, body string) {
				t.Helper()
				assert.Contains(t, body, `"delta":"hello"`)
				assert.NotContains(t, body, "event: response.incomplete\n")
				assert.NotContains(t, body, "event: response.completed\n")
				assert.Equal(t, 1, strings.Count(body, "event: response.failed\n"))
				frames := strings.Split(strings.TrimSpace(body), "\n\n")
				last := frames[len(frames)-1]
				prefix := "event: response.failed\ndata: "
				require.True(t, strings.HasPrefix(last, prefix), last)
				var event struct {
					Response struct {
						Error struct{ Code string }
						Usage json.RawMessage
					}
				}
				require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(last, prefix)), &event))
				assert.Equal(t, "upstream_error", event.Response.Error.Code)
				assert.JSONEq(t, `null`, string(event.Response.Usage))
			},
		},
		{
			name:  "ProviderWire does not expose native evidence from an empty flat error",
			frame: `{"type":"error","sequence_number":3,"message":"","code":"429"}`,
			respond: func(t *testing.T, h *harness, auth credential) (int, string) {
				t.Helper()
				return do(t, catalogLanguageRequest(t, h.url("language-model"), "public", unaryBody, true, auth))
			},
			verify: func(t *testing.T, body string) {
				t.Helper()
				assert.Contains(t, body, `"delta":"hello"`)
				var failures []map[string]json.RawMessage
				for _, frame := range strings.Split(strings.TrimSpace(body), "\n\n") {
					data, found := strings.CutPrefix(frame, "data: ")
					if !found || data == "[DONE]" {
						continue
					}
					var event struct {
						Type  string
						Error map[string]json.RawMessage
					}
					require.NoError(t, json.Unmarshal([]byte(data), &event))
					if event.Type == "error" {
						failures = append(failures, event.Error)
					}
				}
				require.Len(t, failures, 1)
				err := failures[0]
				assert.JSONEq(t, `"provider_error"`, string(err["code"]))
				assert.JSONEq(t, `false`, string(err["retryable"]))
				assert.NotContains(t, err, "statusCode")
				assert.NotContains(t, string(err["data"]), `"nativeError"`)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			native := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				assert.Equal(t, "/v1/responses", req.URL.Path)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, prelude+"data: "+tc.frame+"\n\n")
			}))
			native.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
			native.StartTLS()
			t.Cleanup(native.Close)
			h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: map[string]string{
				"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(openAIEndpointCatalog, native.URL+"/v1"),
				"OPENAI_SECRET":           endpointCatalogKey,
			}})
			auth := bearer(h.host.AddServiceAccount("openai-error-witness", testNamespace))
			status, body := tc.respond(t, h, auth)
			require.Equal(t, http.StatusOK, status, body)
			tc.verify(t, body)
		})
	}
}

func writeOpenAIEndpointResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"id":"resp_test","object":"response","created_at":1,"status":"completed","model":"gpt-4.1","output":[{"type":"message","id":"msg_test","role":"assistant","status":"completed","content":[{"type":"output_text","text":"trusted openai","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`)
}
