package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		code, body := sendObject(t, t.Context(), method, catalogURL(h.server.URL, name), token, catalogDocument(t, providers, secure))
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
