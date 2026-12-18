package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/simple"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const catalogKey = "sentinel-catalog-provider-key"

func catalogURL(base, name string) string {
	url := base + strings.Replace(RoutePrefix(), "{namespace}", testNamespace, 1) + "/modelcatalogs"
	if name != "" {
		url += "/" + name
	}
	return url
}

func catalogDocument(t *testing.T, providers map[string]any, secure map[string]any) string {
	t.Helper()
	models := map[string]any{}
	for name := range providers {
		models["model-"+name] = map[string]any{"name": "Model", "primary": map[string]any{"provider": name, "model": "native"}}
	}
	object := map[string]any{
		"apiVersion": "aigateway.ext.grafana.app/v1alpha1",
		"kind":       "ModelCatalog",
		"metadata":   map[string]any{"name": "default"},
		"spec":       map[string]any{"providers": providers, "models": models},
	}
	if secure != nil {
		object["secure"] = secure
	}
	body, err := json.Marshal(object)
	require.NoError(t, err)
	return string(body)
}

func sendObject(t *testing.T, ctx context.Context, method, url, token, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("X-Access-Token", token)
	request.Header.Set("Content-Type", "application/json")
	return do(t, request)
}

func TestProvider_ManagesTheManifestKinds(t *testing.T) {
	data := manifestdata.LocalManifest().ManifestData
	for _, tc := range []struct {
		name string
		gw   func(t *testing.T) *Gateway
	}{
		{name: "running", gw: func(t *testing.T) *Gateway { return newHarness(t, platformhost.TopologyCloud).gateway }},
		{name: "idle", gw: func(t *testing.T) *Gateway {
			gw, err := New(Options{LookupEnv: lookup(map[string]string{})})
			require.NoError(t, err)
			require.True(t, gw.Idle())
			return gw
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := tc.gw(t).Provider()
			built, err := provider.NewApp(app.Config{ManifestData: *provider.Manifest().ManifestData})
			require.NoError(t, err)
			application, ok := built.(*simple.App)
			require.True(t, ok)
			require.NoError(t, application.ValidateManifest(*data))
			var kinds []string
			for _, kind := range application.ManagedKinds() {
				kinds = append(kinds, kind.Kind())
			}
			assert.ElementsMatch(t, []string{"ModelCatalog", "Middleware"}, kinds)
		})
	}
}

func TestCatalogAdmission_ThroughThePluginProtocol(t *testing.T) {
	h := newHarness(t, platformhost.TopologyCloud)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	token := h.serviceToken(t, testInternalService)
	providers := map[string]any{"anthropic": map[string]any{"type": "anthropic"}}

	code, body := sendObject(t, ctx, http.MethodPost, catalogURL(h.server.URL, ""), token, catalogDocument(t, providers, map[string]any{"anthropic": map[string]any{"create": catalogKey}}))
	require.Equal(t, http.StatusCreated, code, body)
	assert.NotContains(t, body, catalogKey)
	var created struct {
		Secure map[string]map[string]any `json:"secure"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	name, _ := created.Secure["anthropic"]["name"].(string)
	require.NotEmpty(t, name)
	assert.Equal(t, map[string]any{"name": name}, created.Secure["anthropic"])
	stored, ok := h.host.SecureValue(testNamespace, name)
	require.True(t, ok)
	assert.Equal(t, catalogKey, stored)

	code, body = sendObject(t, ctx, http.MethodPut, catalogURL(h.server.URL, "default"), token, catalogDocument(t, providers, nil))
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, name)

	refused := []struct {
		name   string
		method string
		path   string
		body   string
		reason string
	}{
		{name: "base URL", method: http.MethodPost, reason: "providers.anthropic.baseURL is not a listed custom endpoint", body: catalogDocument(t, map[string]any{"anthropic": map[string]any{"type": "anthropic", "baseURL": "https://backend.invalid"}}, map[string]any{"anthropic": map[string]any{"create": catalogKey}})},
		{name: "removing a used key", method: http.MethodPut, path: "default", reason: "providers.anthropic requires the secure value secure.anthropic", body: catalogDocument(t, providers, map[string]any{"anthropic": map[string]any{"remove": true}})},
		{name: "another secret by name", method: http.MethodPut, path: "default", reason: "secure.anthropic must not reference a secret by name", body: catalogDocument(t, providers, map[string]any{"anthropic": map[string]any{"name": "shared"}})},
		{name: "provider without a key", method: http.MethodPut, path: "default", reason: "providers.openai requires the secure value secure.openai", body: catalogDocument(t, map[string]any{"anthropic": map[string]any{"type": "anthropic"}, "openai": map[string]any{"type": "openai"}}, map[string]any{"anthropic": map[string]any{"create": catalogKey}})},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			code, body := sendObject(t, ctx, tc.method, catalogURL(h.server.URL, tc.path), token, tc.body)
			assert.Equal(t, http.StatusBadRequest, code, body)
			assert.Contains(t, body, "admission hook for ModelCatalog denied the request: modelcatalog: "+tc.reason)
			assert.NotContains(t, body, catalogKey)
		})
	}
	assert.NotContains(t, h.logs.String(), catalogKey)

	code, body = sendObject(t, ctx, http.MethodGet, catalogURL(h.server.URL, "default"), token, "")
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, name)
	code, body = sendObject(t, ctx, http.MethodDelete, catalogURL(h.server.URL, "default"), token, "")
	require.Equal(t, http.StatusOK, code, body)
	_, ok = h.host.SecureValue(testNamespace, name)
	assert.False(t, ok)
}

func TestCatalogAdmission_BedrockThroughPluginProtocol(t *testing.T) {
	const before = `{"accessKeyId":"saved-access-before","secretAccessKey":"saved-secret-before"}`
	const after = `{"accessKeyId":"saved-access-after","secretAccessKey":"saved-secret-after","sessionToken":"saved-session-after"}`
	h := newHarness(t, platformhost.TopologyCloud)
	token := h.serviceToken(t, testInternalService)
	providers := map[string]any{"aws": map[string]any{"type": "bedrock", "region": "us-east-2"}}
	create := func(raw string) map[string]any { return map[string]any{"aws": map[string]any{"create": raw}} }
	endpoint := catalogURL(h.server.URL, "default")
	ownedName := func(body string) string {
		for _, key := range []string{"saved-access-", "saved-secret-", "saved-session-"} {
			assert.NotContains(t, body, key)
		}
		var object struct {
			Secure map[string]map[string]any `json:"secure"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &object))
		require.Len(t, object.Secure, 1)
		require.Len(t, object.Secure["aws"], 1)
		name, _ := object.Secure["aws"]["name"].(string)
		require.NotEmpty(t, name)
		return name
	}
	status, body := sendObject(t, t.Context(), http.MethodPost, catalogURL(h.server.URL, ""), token, catalogDocument(t, providers, create(before)))
	require.Equal(t, http.StatusCreated, status)
	name := ownedName(body)
	stored, ok := h.host.SecureValue(testNamespace, name)
	require.True(t, ok && stored == before)

	for _, keep := range []map[string]any{nil, {"aws": map[string]any{"name": name}}} {
		status, body := sendObject(t, t.Context(), http.MethodPut, endpoint, token, catalogDocument(t, providers, keep))
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, name, ownedName(body))
	}
	status, body = sendObject(t, t.Context(), http.MethodPut, endpoint, token, catalogDocument(t, providers, create(after)))
	require.Equal(t, http.StatusOK, status)
	replacement := ownedName(body)
	assert.NotEqual(t, name, replacement)
	stored, ok = h.host.SecureValue(testNamespace, replacement)
	require.True(t, ok && stored == after)
	status, body = sendObject(t, t.Context(), http.MethodGet, endpoint, token, "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, replacement, ownedName(body))
	for _, key := range []string{"saved-access-", "saved-secret-", "saved-session-"} {
		assert.NotContains(t, h.logs.String(), key)
	}
}

func TestPluginProcess_ValidatesKindsWithoutLoggingSecrets(t *testing.T) {
	p := launchPlugin(t, buildPlugin(t), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	token, err := p.host.ServiceToken(testInternalService, testNamespace)
	require.NoError(t, err)
	providers := map[string]any{"anthropic": map[string]any{"type": "anthropic"}}

	code, body := sendObject(t, ctx, http.MethodPost, catalogURL(p.server.URL, ""), token, catalogDocument(t, map[string]any{"anthropic": map[string]any{"type": "anthropic", "baseURL": "https://backend.invalid"}}, map[string]any{"anthropic": map[string]any{"create": catalogKey}}))
	assert.Equal(t, http.StatusBadRequest, code, body)
	assert.NotContains(t, body, catalogKey)
	code, body = sendObject(t, ctx, http.MethodPost, catalogURL(p.server.URL, ""), token, catalogDocument(t, providers, map[string]any{"anthropic": map[string]any{"create": catalogKey}}))
	assert.Equal(t, http.StatusCreated, code, body)
	assert.NotContains(t, body, catalogKey)
	for _, document := range []string{
		middlewareDocument("model-access", "model-access", true, `"modelAccess":{"note":"`+middlewareSentinel+`"}`),
		middlewareDocument("other", "model-access", true, `"modelAccess":{"`+middlewareSentinel+`":"`+middlewareSentinel+`"}`),
	} {
		code, body = sendObject(t, ctx, http.MethodPost, middlewareURL(p.server.URL, ""), token, document)
		assert.Equal(t, http.StatusBadRequest, code, body)
		assert.NotContains(t, body, middlewareSentinel)
	}

	p.process.Stop()
	assert.Contains(t, p.logs.String(), "validation failed")
	for _, secret := range []string{catalogKey, middlewareSentinel} {
		assert.NotContains(t, p.logs.String(), secret)
		assert.NotContains(t, p.raw.String(), secret)
	}
}
