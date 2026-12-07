package gateway

import (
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

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestOperatorCatalog_BedrockWorkloadIsListedOnly(t *testing.T) {
	var credentialsCalls, inventoryCalls atomic.Int32
	credentials := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		credentialsCalls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer credentials.Close()
	isolateOperatorBedrockAWS(t, credentials.URL)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inventoryCalls.Add(1)
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, providerSecret, r.Header.Get("X-Api-Key"))
		_, _ = io.WriteString(w, `{"data":[{"id":"other-model"},{"id":"blocked"}],"has_more":false}`)
	}))
	defer other.Close()
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(`providers:
  aws: {type: bedrock, region: us-east-2}
  team: {type: anthropic, apiKeyEnv: ANTHROPIC_SECRET, baseURL: %s, serveAllModels: true, modelBlocklist: [blocked]}
models:
  assistant:
    name: Assistant
    aliases: [aws-alias]
    primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}
`, other.URL),
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	for _, tc := range []struct{ id, request string }{
		{"aws/amazon.nova-lite-v1:0", unaryBody},
		{"aws/other-model", `{"prompt":[],"providerOptions":{"gateway":{"only":["bedrock"]}}}`},
		{"aws-alias", `{"prompt":[],"providerOptions":{"gateway":{"models":["aws/other-model"]}}}`},
		{"team/blocked", unaryBody},
		{"aws-alias", `{"prompt":[],"providerOptions":{"gateway":{"models":["team/blocked"]}}}`},
	} {
		status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), tc.id, tc.request, false, internal))
		assert.Equal(t, http.StatusNotFound, status, body)
		assert.Contains(t, body, `"code":"model_not_found"`)
		assert.NotContains(t, body, credentials.URL)
	}
	assert.Zero(t, inventoryCalls.Load())
	assert.Zero(t, credentialsCalls.Load())
	for range 2 {
		status, body := do(t, discoveryRequest(t, h.url("config"), internal))
		require.Equal(t, http.StatusOK, status, body)
		assert.Contains(t, body, `"id":"assistant"`)
		assert.Contains(t, body, `"aliases":["aws-alias"]`)
		assert.Contains(t, body, `"provider":"bedrock"`)
		assert.Contains(t, body, `"id":"team/other-model"`)
		assert.NotContains(t, body, `"id":"aws/`)
		assert.NotContains(t, body, "team/blocked")
		assert.NotContains(t, body, credentials.URL)
		assert.NotContains(t, body, providerSecret)
	}
	assert.EqualValues(t, 1, inventoryCalls.Load())
	assert.Zero(t, credentialsCalls.Load())
}

func TestOperatorCatalog_QualifiedModels(t *testing.T) {
	native := newFakeAnthropic(t)
	var probes atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			probes.Add(1)
			assert.Equal(t, providerSecret, r.Header.Get("X-Api-Key"))
			_, _ = io.WriteString(w, `{"data":[{"id":"org/new"},{"id":"blocked"},{"id":"alias"},{"id":"listed"},{"id":"`+providerSecret+`"}],"has_more":false}`)
			return
		}
		native.handler().ServeHTTP(w, r)
	}))
	t.Cleanup(backend.Close)
	other := newFakeAnthropic(t)
	const otherKey = "dummy-other-key"
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"OTHER_KEY": otherKey,
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(`providers:
  team:
    type: anthropic
    apiKeyEnv: ANTHROPIC_SECRET
    baseURL: %s
    serveAllModels: true
    modelBlocklist: [blocked]
  other:
    type: anthropic
    apiKeyEnv: OTHER_KEY
    baseURL: %s
models:
  team/listed:
    name: Listed
    aliases: [team/alias]
    primary: {provider: other, model: listed-backend}
  with-grants:
    name: Route with grants
    primary:
      provider: team
      model: org/new
      serverFallbacks: {models: [allowed]}
    fallback: [{provider: other, model: backup}]
`, backend.URL, other.server.URL),
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	byok := bearer(h.host.AddServiceAccount("request-account", testNamespace))
	status, body := do(t, discoveryRequest(t, h.url("config"), byok))
	require.Equal(t, http.StatusBadRequest, status, body)
	assert.Zero(t, probes.Load())

	const routed = `{"prompt":[],"providerOptions":{"gateway":{"only":["anthropic"]}}}`
	for _, tc := range []struct{ id, request string }{
		{"team/blocked", unaryBody},
		{"team/blocked", routed},
		{"other/unlisted", unaryBody},
		{"other/unlisted", routed},
		{"team/org/new", `{"prompt":[],"providerOptions":{"gateway":{"models":["team/blocked"]}}}`},
	} {
		status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), tc.id, tc.request, false, internal))
		assert.Equal(t, http.StatusNotFound, status, body)
		assert.Contains(t, body, `"code":"model_not_found"`)
	}
	for _, request := range []string{
		`{"prompt":[],"providerOptions":{"anthropic":{"fallbacks":[{"model":"allowed"}]}}}`,
		`{"prompt":[],"providerOptions":{"anthropic":{"fallbacks":[{"model":"allowed"}]},"gateway":{"only":["anthropic"]}}}`,
	} {
		status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "team/org/new", request, false, internal))
		assert.Equal(t, http.StatusBadRequest, status, body)
	}
	assert.Zero(t, native.requests.Load())
	assert.Zero(t, other.requests.Load(), "unlisted selectors do not inherit the listed fallback")

	for _, request := range []string{unaryBody, routed} {
		status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "team/org/new", request, false, internal))
		require.Equal(t, http.StatusOK, status, body)
		assert.Contains(t, body, `"canonicalModelId":"team/org/new"`)
		assert.Contains(t, body, `"modelId":"org/new"`)
		for _, id := range []string{"team/listed", "team/alias"} {
			status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), id, request, false, internal))
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, `"modelId":"listed-backend"`)
		}
	}
	keys, calls := native.nativeCalls()
	assert.Equal(t, []string{providerSecret, providerSecret}, keys)
	for _, call := range calls {
		assert.Contains(t, call, `"model":"org/new"`)
	}
	keys, _ = other.nativeCalls()
	assert.Equal(t, []string{otherKey, otherKey, otherKey, otherKey}, keys)
	assert.Zero(t, probes.Load(), "invocation did not need inventory")

	for range 2 {
		response, err := http.DefaultClient.Do(discoveryRequest(t, h.url("config"), internal))
		require.NoError(t, err)
		raw, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		require.NoError(t, err)
		body = string(raw)
		require.Equal(t, http.StatusOK, response.StatusCode, body)
		assert.Equal(t, "no-store", response.Header.Get("Cache-Control"))
		assert.Contains(t, body, `"id":"team/listed"`)
		assert.Contains(t, body, `"aliases":["team/alias"]`)
		assert.Contains(t, body, `"id":"team/org/new"`)
		assert.Contains(t, body, `"modelId":"team/org/new"`)
		assert.NotContains(t, body, `"id":"team/alias"`)
		assert.NotContains(t, body, "team/blocked")
		assert.NotContains(t, body, providerSecret)
	}
	assert.EqualValues(t, 1, probes.Load())

	native.failModel.Store("org/new")
	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "team/org/new", unaryBody, false, internal))
	assert.Equal(t, http.StatusServiceUnavailable, status, body)
	assert.EqualValues(t, 4, other.requests.Load(), "a retryable error must not invoke the listed route's fallback")

	const explicit = `{"prompt":[],"providerOptions":{"gateway":{"models":["team/another"]}}}`
	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "team/org/new", explicit, false, internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"modelId":"org/new"`)
	assert.Contains(t, body, `"modelId":"another"`)
	assert.EqualValues(t, 4, other.requests.Load())
	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "team/another", routed, false, internal))
	require.Equal(t, http.StatusOK, status, body)
	longID := "team/" + strings.Repeat("z", 124)
	priorLogs := h.logs.String()
	assert.Contains(t, priorLogs, `"ai_sdk.model":"team/another"`)
	before := unlistedRequestCount(t, h)
	status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), longID, unaryBody, false, internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"canonicalModelId":"`+longID+`"`)
	var records int
	for line := range strings.SplitSeq(strings.TrimSpace(strings.TrimPrefix(h.logs.String(), priorLogs)), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		switch record["ai_sdk.event"] {
		case "aisdk.model.generate.start", "aisdk.model.generate.finish":
			records++
			assert.NotContains(t, record, "ai_sdk.model")
			assert.NotContains(t, record, "gen_ai.request.model")
		}
	}
	assert.Equal(t, 2, records)
	assert.Equal(t, before+1, unlistedRequestCount(t, h))
	metrics := h.metrics(t)
	assert.Contains(t, metrics, `model="unlisted"`)
	assert.NotContains(t, metrics, `model="team/org/new"`)
	assert.NotContains(t, metrics, `model="team/another"`)
	assert.Contains(t, metrics, `model="team/listed"`)
	assert.NotContains(t, metrics, longID)
}

func TestOperatorCatalog_DiscoveryUsesCompatibleBaseURL(t *testing.T) {
	const (
		key       = "dummy-compatible-key"
		versioned = "claude-sonnet-4@20250514"
	)
	instance := strings.Repeat("p", config.MaxPublicIDBytes-config.MaxListedModelIDBytes)
	atLimit := strings.Repeat("a", config.MaxListedModelIDBytes-1)
	overLimit := atLimit + "a"
	require.NoError(t, config.ValidatePublicID(overLimit))
	require.Error(t, config.ValidatePublicID(instance+"/"+overLimit))
	var probes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /custom/v1/models", func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		_, _ = fmt.Fprintf(w, `{"data":[{"id":%q},{"id":%q},{"id":%q},{"id":"has space"},{"id":"org/new+v2"}]}`, versioned, atLimit, overLimit)
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"COMPATIBLE_KEY": key,
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(`providers:
  %s:
    type: openai-compatible
    apiKeyEnv: COMPATIBLE_KEY
    baseURL: %s/custom/v1
    providerName: vendor
    serveAllModels: true
models: {}
`, instance, backend.URL),
	}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	status, body := do(t, discoveryRequest(t, h.url("config"), internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, []string{instance + "/" + atLimit, instance + "/" + versioned, instance + "/org/new+v2"}, validDiscoveryIDs(t, []byte(body)))
	assert.Contains(t, body, `"providerModelId":"`+versioned+`"`)
	assert.Contains(t, body, `"provider":"vendor"`)
	assert.EqualValues(t, 1, probes.Load())
}

func unlistedRequestCount(t *testing.T, h *harness) float64 {
	t.Helper()
	families, err := h.registry.Gather()
	require.NoError(t, err)
	var total float64
	for _, family := range families {
		if family.GetName() != "aisdk_model_requests_total" {
			continue
		}
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetName() == "model" && label.GetValue() == "unlisted" {
					total += metric.GetCounter().GetValue()
				}
			}
		}
	}
	return total
}
