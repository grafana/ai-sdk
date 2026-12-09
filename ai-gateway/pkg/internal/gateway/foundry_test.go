package gateway

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const (
	foundryKey        = "dummy-foundry-api-key"
	foundryClaude     = "claude-sonnet-5-5"
	foundryDeployment = "assistant-sonnet"
	foundryRawRequest = `{"prompt":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"maxOutputTokens":16,"includeRawChunks":true}`
	foundryCatalog    = `providers:
  foundry: {type: azure-foundry, baseURL: %s, apiKeyEnv: FOUNDRY_TEST_KEY}
models:
  grafana/sonnet:
    name: Sonnet
    aliases: [assistant]
    primary: {provider: foundry, model: claude-sonnet-5-5, deployment: assistant-sonnet}
`
)

func TestGateway_OperatorFoundry(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://unused.invalid/ambient")
	t.Setenv("ANTHROPIC_API_KEY", "dummy-ambient-anthropic-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "dummy-ambient-auth-token")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "api-key: dummy-ambient-custom-key\nX-Ambient: unwanted")
	native, baseURL := newFoundryBackend(t, false)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(foundryCatalog, baseURL),
		"FOUNDRY_TEST_KEY":        foundryKey,
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	denied := accessToken(h.serviceToken(t, "unlisted-service"))
	status, body := do(t, discoveryRequest(t, h.url("config"), internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"models":[{"id":"grafana/sonnet","name":"Sonnet","specification":{"specificationVersion":"v4","provider":"grafana","modelId":"grafana/sonnet"},"gateway":{"aliases":["assistant"],"primary":{"providerInstance":"foundry","provider":"azure","providerModelId":"claude-sonnet-5-5"},"fallbacks":[]}}]}`, body)
	status, _ = do(t, discoveryRequest(t, h.url("config"), denied))
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = do(t, catalogLanguageRequest(t, h.url("language-model"), "assistant", unaryBody, false, denied))
	assert.Equal(t, http.StatusForbidden, status)
	assert.Zero(t, native.requests.Load(), "startup, discovery and denied calls do not probe Foundry")

	for _, tc := range []struct {
		name, path, modelField, modelID, terminal string
	}{
		{"providerwire", "language-model", "modelId", foundryClaude, `"type":"finish"`},
		{"messages", "v1/messages", "model", "grafana/sonnet", "event: message_stop"},
		{"chat", "v1/chat/completions", "model", foundryClaude, "[DONE]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				id := "assistant"
				if stream {
					id = "grafana/sonnet"
				}
				var request *http.Request
				if tc.path == "language-model" {
					requestBody := unaryBody
					if stream {
						requestBody = foundryRawRequest
					}
					request = catalogLanguageRequest(t, h.url(tc.path), id, requestBody, stream, internal)
				} else {
					body := fmt.Sprintf(`{"model":%q,"stream":%t,"max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, id, stream)
					request = chatRequest(t, h.url(tc.path), body, internal)
				}
				status, response := do(t, request)
				require.Equal(t, http.StatusOK, status, response)
				if tc.path == "language-model" {
					assertFoundryProviderWireIdentity(t, response, stream)
				} else {
					assert.Contains(t, response, fmt.Sprintf(`%q:%q`, tc.modelField, tc.modelID))
					assert.NotContains(t, response, foundryDeployment)
				}
				if stream {
					assert.Contains(t, response, "first")
					assert.Contains(t, response, "second")
					assert.Contains(t, response, tc.terminal)
				} else {
					assert.Contains(t, response, "hello")
				}
			}
		})
	}
	keys, bodies := native.nativeCalls()
	assert.Equal(t, []string{foundryKey, foundryKey, foundryKey, foundryKey, foundryKey, foundryKey}, keys)
	for i, body := range bodies {
		assert.Contains(t, body, `"model":"`+foundryDeployment+`"`)
		assert.Contains(t, body, `"text":"hi"`)
		assert.Equal(t, i%2 == 1, strings.Contains(body, `"stream":true`))
	}
}

func assertFoundryProviderWireIdentity(t *testing.T, body string, stream bool) {
	t.Helper()
	assert.Contains(t, body, `"provider":"azure"`)
	if !stream {
		var result struct {
			Response struct {
				ModelID string `json:"modelId"`
			} `json:"response"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &result))
		assert.Equal(t, foundryClaude, result.Response.ModelID)
		return
	}
	var models []string
	var rawStart bool
	for _, part := range foundryWireParts(t, body, true) {
		if part.Type == "response-metadata" {
			models = append(models, part.ModelID)
		}
		if part.Type == "raw" && part.RawValue.Type == "message_start" {
			rawStart = true
			assert.Equal(t, foundryDeployment, part.RawValue.Message.Model)
		}
	}
	assert.Equal(t, []string{foundryClaude}, models)
	assert.True(t, rawStart, "the native message-start event remains raw")
}

type foundryWireMarker struct {
	Type string `json:"type"`
	To   struct {
		Model string `json:"model"`
	} `json:"to"`
}

type foundryWirePart struct {
	Type             string                       `json:"type"`
	Kind             string                       `json:"kind"`
	ModelID          string                       `json:"modelId"`
	ProviderMetadata map[string]foundryWireMarker `json:"providerMetadata"`
	RawValue         struct {
		Type         string            `json:"type"`
		ContentBlock foundryWireMarker `json:"content_block"`
		Message      struct {
			Model string `json:"model"`
		} `json:"message"`
	} `json:"rawValue"`
}

func foundryWireParts(t *testing.T, body string, stream bool) []foundryWirePart {
	t.Helper()
	if !stream {
		var result struct {
			Content []foundryWirePart `json:"content"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &result))
		return result.Content
	}
	var parts []foundryWirePart
	for line := range strings.SplitSeq(body, "\n") {
		if payload, ok := strings.CutPrefix(line, "data: "); ok {
			var part foundryWirePart
			require.NoError(t, json.Unmarshal([]byte(payload), &part))
			parts = append(parts, part)
		}
	}
	return parts
}

func TestGateway_OperatorFoundryPreservesNativeFallbackMarker(t *testing.T) {
	_, baseURL := newFoundryBackend(t, true)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(foundryCatalog, baseURL),
		"FOUNDRY_TEST_KEY":        foundryKey,
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	for _, stream := range []bool{false, true} {
		status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "assistant", foundryRawRequest, stream, internal))
		require.Equal(t, http.StatusOK, status, body)
		assertFoundryProviderWireIdentity(t, body, stream)
		var custom, raw []string
		for _, part := range foundryWireParts(t, body, stream) {
			if part.Type == "custom" && part.Kind == "anthropic.fallback" {
				custom = append(custom, part.ProviderMetadata["anthropic"].To.Model)
			}
			if part.Type == "raw" && part.RawValue.ContentBlock.Type == "fallback" {
				raw = append(raw, part.RawValue.ContentBlock.To.Model)
			}
		}
		assert.Equal(t, []string{foundryDeployment}, custom)
		if stream {
			assert.Equal(t, []string{foundryDeployment}, raw)
		}
		assert.NotContains(t, body, `"servedModelId"`)
	}
}

func TestGateway_OperatorFoundryIsolation(t *testing.T) {
	native, baseURL := newFoundryBackend(t, false)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(foundryCatalog, baseURL),
		"FOUNDRY_TEST_KEY":        foundryKey,
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	byok := bearer(h.host.AddServiceAccount("request-account", testNamespace))
	for _, tc := range []struct {
		name, selector, body string
		auth                 credential
		status               int
	}{
		{"unlisted", "foundry/" + foundryClaude, unaryBody, internal, http.StatusNotFound},
		{"BYOK cannot select the alias", "assistant", unaryBody, byok, http.StatusBadRequest},
		{"BYOK cannot select Azure", "azure/" + foundryClaude, `{"prompt":[],"providerOptions":{"gateway":{"byok":{"azure":[{"apiKey":"dummy-request-key"}]}}}}`, byok, http.StatusBadRequest},
		{"configured callers cannot switch to BYOK", "assistant", `{"prompt":[],"providerOptions":{"gateway":{"byok":{"anthropic":[{"apiKey":"dummy-request-key"}]}}}}`, internal, http.StatusBadRequest},
		{"skills are refused", "assistant", `{"prompt":[],"providerOptions":{"anthropic":{"container":{"skills":[{"type":"anthropic","skillId":"pptx"}]}}}}`, internal, http.StatusBadRequest},
		{"server fallbacks are refused", "assistant", `{"prompt":[],"providerOptions":{"anthropic":{"fallbacks":"default"}}}`, internal, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), tc.selector, tc.body, false, tc.auth))
			assert.Equal(t, tc.status, status, body)
			assert.NotContains(t, body, foundryKey)
		})
	}

	saved := newFakeAnthropic(t)
	useNativeAnthropic(t, saved)
	const savedCatalog = `{"metadata":{"name":%q},"spec":{"providers":{"foundry":{"type":%q}},"models":{"grafana/sonnet":{"name":"Saved","aliases":["assistant"],"primary":{"provider":"foundry","model":"claude-saved"}}}},"secure":{"foundry":{"create":%q}}}`
	catalogs := catalogURL(h.server.URL, "")
	token := h.serviceToken(t, testInternalService)
	status, response := sendObject(t, t.Context(), http.MethodPost, catalogs, token, fmt.Sprintf(savedCatalog, testCatalogName, "azure-foundry", routeCatalogKey))
	assert.Equal(t, http.StatusBadRequest, status, response)
	assert.Contains(t, response, "providers.foundry.type")
	status, response = sendObject(t, t.Context(), http.MethodPost, catalogs, token, fmt.Sprintf(savedCatalog, testCatalogName, "anthropic", routeCatalogKey))
	require.Equal(t, http.StatusCreated, status, response)
	status, response = do(t, catalogLanguageRequest(t, h.catalogURL("language-model"), "assistant", unaryBody, false, byok))
	require.Equal(t, http.StatusOK, status, response)
	keys, bodies := saved.nativeCalls()
	assert.Equal(t, []string{routeCatalogKey}, keys)
	require.Len(t, bodies, 1)
	assert.Contains(t, bodies[0], `"model":"claude-saved"`)
	assert.Zero(t, native.requests.Load())
}

func TestGateway_OperatorFoundryFallback(t *testing.T) {
	native, baseURL := newFoundryBackend(t, false)
	var primaryCalls atomic.Int32
	var commit atomic.Bool
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		primaryCalls.Add(1)
		if commit.Load() {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `event: message_start
data: {"type":"message_start","message":{"id":"msg_primary","type":"message","role":"assistant","content":[],"model":"claude-primary","usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"committed primary"}}

event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"busy"}}

`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	}))
	t.Cleanup(primary.Close)
	catalog := fmt.Sprintf(`providers:
  direct: {type: anthropic, baseURL: %s, apiKeyEnv: ANTHROPIC_SECRET}
  foundry: {type: azure-foundry, baseURL: %s/anthropic/, apiKeyEnv: FOUNDRY_TEST_KEY}
models:
  mixed:
    name: Mixed
    primary: {provider: direct, model: claude-primary}
    fallback:
      - {provider: foundry, model: claude-sonnet-5-5, deployment: failed-deployment}
      - {provider: foundry, model: claude-sonnet-5-5, deployment: assistant-sonnet}
  other-label:
    name: Other label
    primary: {provider: foundry, model: claude-haiku-5-5, deployment: failed-deployment}
`, primary.URL, baseURL)
	native.failModel.Store("failed-deployment")
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": catalog,
		"FOUNDRY_TEST_KEY":        foundryKey,
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	status, body := do(t, discoveryRequest(t, h.url("config"), internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"primary":{"providerInstance":"direct","provider":"anthropic","providerModelId":"claude-primary"},"fallbacks":[{"providerInstance":"foundry","provider":"azure","providerModelId":"claude-sonnet-5-5"},{"providerInstance":"foundry","provider":"azure","providerModelId":"claude-sonnet-5-5"}]`)
	assert.Zero(t, primaryCalls.Load())
	assert.Zero(t, native.requests.Load())

	for _, tc := range []struct {
		body        string
		stream      bool
		wantPrimary int32
		wantFoundry int32
	}{
		{unaryBody, false, 1, 2},
		{unaryBody, true, 2, 4},
		{`{"prompt":[],"maxOutputTokens":16,"providerOptions":{"gateway":{"only":["azure"]}}}`, false, 2, 6},
		{`{"prompt":[],"maxOutputTokens":16,"providerOptions":{"gateway":{"order":["azure","anthropic"]}}}`, false, 2, 8},
	} {
		status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "mixed", tc.body, tc.stream, internal))
		require.Equal(t, http.StatusOK, status, body)
		assert.Contains(t, body, `"modelId":"`+foundryClaude+`"`)
		assert.Equal(t, tc.wantPrimary, primaryCalls.Load())
		assert.Equal(t, tc.wantFoundry, native.requests.Load())
	}
	_, bodies := native.nativeCalls()
	for i, body := range bodies {
		want := []string{"failed-deployment", foundryDeployment}[i%2]
		assert.Contains(t, body, `"model":"`+want+`"`)
	}

	commit.Store(true)
	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "mixed", unaryBody, true, internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "committed primary")
	assert.Contains(t, body, `"type":"error"`)
	assert.EqualValues(t, 3, primaryCalls.Load())
	assert.EqualValues(t, 8, native.requests.Load(), "a committed primary is never replayed on Foundry")

	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "other-label", `{"prompt":[],"maxOutputTokens":16,"providerOptions":{"gateway":{"models":["mixed"],"only":["azure"]}}}`, false, internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.EqualValues(t, 3, primaryCalls.Load())
	_, bodies = native.nativeCalls()
	require.Len(t, bodies, 10, "the shared deployment is tried only once despite the different Claude ID")
	assert.Contains(t, bodies[8], `"model":"failed-deployment"`)
	assert.Contains(t, bodies[9], `"model":"assistant-sonnet"`)
}

func TestNew_ValidatesOperatorFoundry(t *testing.T) {
	native, baseURL := newFoundryBackend(t, false)
	for _, tc := range []struct {
		name, old, replacement, key, want string
		lookups                           int
	}{
		{name: "valid", key: providerSecret, lookups: 1},
		{name: "missing endpoint", old: "baseURL: " + baseURL + ", ", want: ".baseURL"},
		{name: "invalid endpoint", old: baseURL, replacement: "https://user:private-endpoint-value@foundry.invalid", want: ".baseURL"},
		{name: "insecure endpoint", old: "https://", replacement: "http://", want: ".baseURL"},
		{name: "invalid endpoint path", old: baseURL, replacement: baseURL + "/v1/messages", want: ".baseURL"},
		{name: "invalid endpoint port", old: baseURL, replacement: "https://foundry.invalid:100000", want: ".baseURL"},
		{name: "wildcard endpoint", old: baseURL, replacement: `"https://*.foundry.invalid/anthropic"`, want: ".baseURL"},
		{name: "malformed IPv6 endpoint", old: baseURL, replacement: `"https://[bad:host]/anthropic"`, want: ".baseURL"},
		{name: "empty endpoint fragment", old: baseURL, replacement: baseURL + "/anthropic#", want: ".baseURL"},
		{name: "missing reference", old: ", apiKeyEnv: ANTHROPIC_SECRET", want: ".apiKeyEnv"},
		{name: "invalid reference", old: "apiKeyEnv: ANTHROPIC_SECRET", replacement: "apiKeyEnv: 'private-reference-marker value'", want: ".apiKeyEnv"},
		{name: "unset key", want: ".apiKeyEnv", lookups: 1},
		{name: "blank key", key: "   ", want: ".apiKeyEnv", lookups: 1},
		{name: "malformed key", key: "invalid\n" + providerSecret, want: ".apiKeyEnv", lookups: 1},
		{name: "non-Claude model", old: foundryClaude, replacement: "gpt-6", want: ".primary.model"},
		{name: "prefixed model", old: foundryClaude, replacement: "anthropic/" + foundryClaude, want: ".primary.model"},
		{name: "missing deployment", old: ", deployment: assistant-sonnet", want: ".primary.deployment"},
		{name: "empty deployment", old: foundryDeployment, replacement: `""`, want: ".primary.deployment"},
		{name: "numeric deployment", old: foundryDeployment, replacement: "123", want: ".primary.deployment"},
		{name: "invalid deployment", old: foundryDeployment, replacement: "private-deployment-marker/path", want: ".primary.deployment"},
		{name: "invalid fallback deployment", old: "aliases: [assistant]", replacement: "aliases: [assistant]\n    fallback: [{provider: foundry, model: claude-haiku-5-5}]", want: ".fallback[0].deployment"},
		{name: "repeated deployment", old: "aliases: [assistant]", replacement: "aliases: [assistant]\n    fallback: [{provider: foundry, model: claude-haiku-5-5, deployment: assistant-sonnet}]", want: "repeats a candidate"},
		{name: "not a direct Anthropic target", old: "type: azure-foundry", replacement: "type: anthropic", want: ".primary.deployment"},
		{name: "skills", old: "deployment: assistant-sonnet", replacement: "deployment: assistant-sonnet, skills: {allow: []}", want: ".primary.skills"},
		{name: "server fallback policy", old: "deployment: assistant-sonnet", replacement: "deployment: assistant-sonnet, serverFallbacks: {allowDefault: true}", want: ".primary.serverFallbacks"},
		{name: "Entra is not supported", old: "apiKeyEnv: ANTHROPIC_SECRET", replacement: "auth: deployment-identity", want: "only accepts type, baseURL and apiKeyEnv"},
		{name: "serve all models", old: "apiKeyEnv: ANTHROPIC_SECRET", replacement: "apiKeyEnv: ANTHROPIC_SECRET, serveAllModels: true", want: "only accepts type, baseURL and apiKeyEnv"},
		{name: "blocklist", old: "apiKeyEnv: ANTHROPIC_SECRET", replacement: "apiKeyEnv: ANTHROPIC_SECRET, modelBlocklist: []", want: "only accepts type, baseURL and apiKeyEnv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, "")
			catalog := fmt.Sprintf(foundryCatalog, baseURL)
			catalog = strings.Replace(catalog, "FOUNDRY_TEST_KEY", "ANTHROPIC_SECRET", 1)
			if tc.old != "" {
				require.Contains(t, catalog, tc.old)
				catalog = strings.Replace(catalog, tc.old, tc.replacement, 1)
			}
			env.values["GF_PLUGIN_MODEL_CATALOG"] = catalog
			if tc.key == "" {
				delete(env.values, "ANTHROPIC_SECRET")
			} else {
				env.values["ANTHROPIC_SECRET"] = tc.key
			}
			gw, logs, err := env.start(t)
			if tc.want == "" {
				require.NoError(t, err)
				assert.False(t, gw.Idle())
			} else {
				require.ErrorContains(t, err, tc.want)
				assert.Nil(t, gw)
				for _, private := range []string{providerSecret, "private-endpoint-value", "private-reference-marker", "private-deployment-marker"} {
					assert.NotContains(t, err.Error(), private)
					assert.NotContains(t, logs, private)
				}
			}
			assert.Equal(t, tc.lookups, env.secrets["ANTHROPIC_SECRET"])
			assert.Zero(t, native.requests.Load())
		})
	}
}

func newFoundryBackend(t *testing.T, fallbackMarker bool) (*fakeAnthropic, string) {
	t.Helper()
	fake := &fakeAnthropic{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/anthropic/v1/messages", r.URL.Path)
		assert.Equal(t, "2023-06-01", r.Header.Get("Anthropic-Version"))
		assert.Equal(t, foundryKey, r.Header.Get("X-Api-Key"))
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Api-Key"))
		assert.Empty(t, r.Header.Get("X-Ambient"))
		response := httptest.NewRecorder()
		fake.handler().ServeHTTP(response, r)
		body := strings.ReplaceAll(response.Body.String(), `"model":"backend-private"`, `"model":"`+foundryDeployment+`"`)
		if fallbackMarker {
			marker := `{"type":"fallback","from":{"model":"from-deployment"},"to":{"model":"` + foundryDeployment + `"}}`
			if response.Header().Get("Content-Type") == "text/event-stream" {
				const textStart = "event: content_block_start\n"
				body = strings.Replace(body, textStart, textStart+`data: {"type":"content_block_start","index":1,"content_block":`+marker+"}\n\n"+textStart, 1)
			} else {
				body = strings.Replace(body, `"content":[`, `"content":[`+marker+`,`, 1)
			}
		}
		w.Header().Set("Content-Type", response.Header().Get("Content-Type"))
		w.WriteHeader(response.Code)
		_, _ = io.WriteString(w, body)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return fake, server.URL
}
