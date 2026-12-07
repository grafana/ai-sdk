package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func savedVertexCredential(t *testing.T, key gatewayVertexKey) string {
	t.Helper()
	var sdk map[string]string
	require.NoError(t, json.Unmarshal([]byte(key.doc), &sdk))
	wire, err := json.Marshal(map[string]string{"clientEmail": key.email, "privateKey": sdk["private_key"]})
	require.NoError(t, err)
	return string(wire)
}

func savedVertexDocument(t *testing.T, providers, secure map[string]any, publisher *string, fallback bool) string {
	t.Helper()
	target := map[string]any{"provider": "gcp", "model": "claude-sonnet-4-6"}
	if publisher != nil {
		target["publisher"] = *publisher
	}
	model := map[string]any{"name": "Vertex model", "primary": target}
	if fallback {
		model["primary"] = map[string]any{"provider": "direct", "model": "native"}
		model["fallback"] = []map[string]any{target}
	}
	object := map[string]any{
		"apiVersion": "aigateway.ext.grafana.app/v1alpha1", "kind": "ModelCatalog",
		"metadata": map[string]any{"name": "default"},
		"spec":     map[string]any{"providers": providers, "models": map[string]any{"model-gcp": model}},
	}
	if secure != nil {
		object["secure"] = secure
	}
	raw, err := json.Marshal(object)
	require.NoError(t, err)
	return string(raw)
}

func TestCatalogAdmission_VertexForbiddenProviderFields(t *testing.T) {
	key := savedVertexCredential(t, newGatewayVertexKey(t, "forbidden-vertex-field@example.invalid"))
	secure := map[string]any{"gcp": map[string]any{"create": key}}

	var schemaProperties map[string]bool
	for _, kind := range manifestdata.LocalManifest().ManifestData.Versions[0].Kinds {
		if kind.Kind == "ModelCatalog" {
			components, err := kind.Schema.AsOpenAPI3()
			require.NoError(t, err)
			schemaProperties = make(map[string]bool)
			for name := range components.Schemas["Provider"].Value.Properties {
				schemaProperties[name] = true
			}
			break
		}
	}
	require.NotEmpty(t, schemaProperties)

	for _, field := range []string{"tokenURI", "token_uri", "credentialFile", "publisher"} {
		t.Run(field, func(t *testing.T) {
			h := newHarness(t, platformhost.TopologyCloud)
			token := h.serviceToken(t, testInternalService)
			assert.True(t, schemaProperties[field], "generated schema must preserve the forbidden field for admission")
			providers := map[string]any{"gcp": map[string]any{
				"type": "vertex", "project": "saved-project", "location": "global",
				field: "forbidden-value-sentinel",
			}}
			document := savedVertexDocument(t, providers, secure, new("anthropic"), false)
			status, body := sendObject(t, t.Context(), http.MethodPost, catalogURL(h.server.URL, ""), token, document)
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Contains(t, body, "providers.gcp."+field)
			assert.NotContains(t, body, "forbidden-value-sentinel")
		})
	}
	assert.False(t, schemaProperties["futureLabel"], "unrelated fields are not reserved")
}

func TestCatalogAdmission_VertexTargetPublisher(t *testing.T) {
	key := savedVertexCredential(t, newGatewayVertexKey(t, "vertex-admission-publisher@example.invalid"))
	for _, tc := range []struct {
		name      string
		publisher *string
		fallback  bool
		wantPath  string
	}{
		{name: "missing primary publisher", wantPath: "primary.publisher"},
		{name: "empty primary publisher", publisher: new(""), wantPath: "primary.publisher"},
		{name: "unknown primary publisher", publisher: new("publisher-sentinel"), wantPath: "primary.publisher"},
		{name: "case-sensitive publisher", publisher: new("Anthropic"), wantPath: "primary.publisher"},
		{name: "missing fallback publisher", fallback: true, wantPath: "fallback[0].publisher"},
		{name: "google fallback publisher", publisher: new("google"), fallback: true, wantPath: "fallback[0].publisher"},
		{name: "valid fallback publisher retained", publisher: new("anthropic"), fallback: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, platformhost.TopologyCloud)
			token := h.serviceToken(t, testInternalService)
			providers := map[string]any{
				"gcp":    map[string]any{"type": "vertex", "project": "saved-project", "location": "global"},
				"direct": map[string]any{"type": "anthropic"},
			}
			secure := map[string]any{"gcp": map[string]any{"create": key}, "direct": map[string]any{"create": catalogKey}}
			document := savedVertexDocument(t, providers, secure, tc.publisher, tc.fallback)
			status, body := sendObject(t, t.Context(), http.MethodPost, catalogURL(h.server.URL, ""), token, document)
			if tc.wantPath != "" {
				assert.Equal(t, http.StatusBadRequest, status)
				assert.Contains(t, body, tc.wantPath)
				assert.NotContains(t, body, "publisher-sentinel")
				return
			}
			require.Equal(t, http.StatusCreated, status)
			assert.Contains(t, body, `"publisher":"anthropic"`)
		})
	}
}

func TestCatalogAdmission_VertexRotationAndTypeChange(t *testing.T) {
	h := newHarness(t, platformhost.TopologyCloud)
	token := h.serviceToken(t, testInternalService)
	first := savedVertexCredential(t, newGatewayVertexKey(t, "first-vertex-secret@example.invalid"))
	second := savedVertexCredential(t, newGatewayVertexKey(t, "second-vertex-secret@example.invalid"))
	const invalid = `{"clientEmail":"invalid-vertex-secret@example.invalid","privateKey":"invalid-private-key-sentinel"}`
	provider := map[string]any{"gcp": map[string]any{"type": "vertex", "project": "catalog-project", "location": "global"}}
	direct := map[string]any{"gcp": map[string]any{"type": "anthropic"}}
	inline := func(key string) map[string]any { return map[string]any{"gcp": map[string]any{"create": key}} }
	readName := func(body string) string {
		t.Helper()
		var response struct {
			Secure map[string]map[string]string
		}
		require.NoError(t, json.Unmarshal([]byte(body), &response))
		require.Len(t, response.Secure, 1)
		entry := response.Secure["gcp"]
		require.Len(t, entry, 1)
		require.NotEmpty(t, entry["name"])
		return entry["name"]
	}
	assertSecretSafe := func(body string) {
		t.Helper()
		assert.NotContains(t, body, "vertex-secret@example.invalid")
		assert.NotContains(t, body, "invalid-private-key-sentinel")
		assert.NotContains(t, body, "PRIVATE KEY")
	}
	mutate := func(method, name string, providers, secure map[string]any, status int) string {
		t.Helper()
		var publisher *string
		if providers["gcp"].(map[string]any)["type"] == "vertex" {
			publisher = new("anthropic")
		}
		document := savedVertexDocument(t, providers, secure, publisher, false)
		code, body := sendObject(t, t.Context(), method, catalogURL(h.server.URL, name), token, document)
		assertSecretSafe(body)
		require.Equal(t, status, code, body)
		return body
	}
	checkStored := func(name, credential string) {
		t.Helper()
		code, body := sendObject(t, t.Context(), http.MethodGet, catalogURL(h.server.URL, "default"), token, "")
		require.Equal(t, http.StatusOK, code, body)
		assertSecretSafe(body)
		assert.Equal(t, name, readName(body))
		value, ok := h.host.SecureValue(testNamespace, name)
		require.True(t, ok)
		assert.True(t, credential == value, "the authorized parent must retain its expected secret")
	}
	name := readName(mutate(http.MethodPost, "", provider, inline(first), http.StatusCreated))
	checkStored(name, first)
	for _, tc := range []struct {
		provider map[string]any
		secure   map[string]any
		reason   string
	}{
		{provider, inline(invalid), "secure.gcp.create must contain a valid Vertex service-account key"},
		{direct, nil, "secure.gcp.create is required"},
		{direct, map[string]any{"gcp": map[string]any{"name": name}}, "secure.gcp.create is required"},
	} {
		body := mutate(http.MethodPut, "default", tc.provider, tc.secure, http.StatusBadRequest)
		assert.Contains(t, body, tc.reason)
		checkStored(name, first)
	}
	rotated := readName(mutate(http.MethodPut, "default", provider, inline(second), http.StatusOK))
	require.NotEqual(t, name, rotated)
	_, exists := h.host.SecureValue(testNamespace, name)
	assert.False(t, exists)
	checkStored(rotated, second)
	plain := readName(mutate(http.MethodPut, "default", direct, inline("synthetic-direct-key"), http.StatusOK))
	mutate(http.MethodPut, "default", provider, nil, http.StatusBadRequest)
	checkStored(plain, "synthetic-direct-key")
	back := readName(mutate(http.MethodPut, "default", provider, inline(first), http.StatusOK))
	checkStored(back, first)
	code, list := sendObject(t, t.Context(), http.MethodGet, catalogURL(h.server.URL, ""), token, "")
	require.Equal(t, http.StatusOK, code, list)
	assertSecretSafe(list)
	assertSecretSafe(h.logs.String())
}
