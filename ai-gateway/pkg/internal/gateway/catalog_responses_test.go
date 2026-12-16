package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const catalogResponsesPath = "/modelcatalogs/" + testCatalogName + "/v1/responses"

func TestCatalogResponses_ParentAccessAndErrors(t *testing.T) {
	h := newHarness(t, platformhost.TopologyCloud)
	native := newFakeAnthropic(t)
	useNativeAnthropic(t, native)
	parent := func() *resource.RouteRequestInfo { return testCatalogInfo(testCatalogParent(t, nil)) }
	for _, tc := range []struct {
		name     string
		caller   bodyTestCaller
		parent   func() *resource.RouteRequestInfo
		path     string
		status   int
		envelope bool
		unread   bool
	}{
		{name: "missing parent", caller: bodyBYOKCaller, status: 500, envelope: true, unread: true},
		{name: "mismatched parent", caller: bodyBYOKCaller, parent: func() *resource.RouteRequestInfo {
			info := parent()
			info.Name = "another-catalog"
			return info
		}, status: 500, envelope: true, unread: true},
		{name: "refused catalog caller", caller: bodyRefusedCaller, parent: parent, status: 403, envelope: true, unread: true},
		{name: "refused namespace caller", caller: bodyRefusedCaller, path: "/v1/responses", status: 403, envelope: true, unread: true},
		{name: "cloud namespace rejects unqualified selector", caller: bodyBYOKCaller, path: "/v1/responses", status: 400, envelope: true},
		{name: "missing decrypted key", caller: bodyBYOKCaller, parent: func() *resource.RouteRequestInfo {
			info := parent()
			info.DecryptedSecureValues = nil
			return info
		}, status: 424, envelope: true},
		{name: "unlisted endpoint", caller: bodyBYOKCaller, path: "/modelcatalogs/" + testCatalogName + "/responses", status: 404, unread: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = catalogResponsesPath
			}
			request := callerRequest(tc.caller, http.MethodPost, path, strings.NewReader(`{"model":"public","input":"hi","store":false}`))
			request.Header.Set("Content-Type", "application/json")
			if tc.parent != nil {
				request = request.WithContext(resource.WithRouteRequestInfo(request.Context(), tc.parent()))
			}
			counter := &countingBody{}
			if tc.unread {
				request.Body = io.NopCloser(counter)
			}
			response := httptest.NewRecorder()
			h.gateway.Handler().ServeHTTP(response, request)
			assert.Equal(t, tc.status, response.Code, response.Body.String())
			if tc.envelope {
				assertResponsesError(t, tc.status, "", response.Body.String())
				assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
			}
			if tc.unread {
				assert.Zero(t, counter.reads.Load())
			}
			assert.Zero(t, native.requests.Load())
			assert.Zero(t, h.anthropic.requests.Load())
		})
	}
}

func serveCatalogResponses(t *testing.T, h *harness, parent *resource.RouteRequestInfo, body string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	request := callerRequest(bodyBYOKCaller, http.MethodPost, catalogResponsesPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if mutate != nil {
		mutate(request)
	}
	request = request.WithContext(resource.WithRouteRequestInfo(request.Context(), parent))
	response := httptest.NewRecorder()
	h.gateway.Handler().ServeHTTP(response, request)
	return response
}

func TestCatalogResponses_ServesUnaryAndStreaming(t *testing.T) {
	h := newHarness(t, platformhost.TopologyCloud)
	native := newFakeAnthropic(t)
	useNativeAnthropic(t, native)
	parent := testCatalogInfo(testCatalogParent(t, func(object map[string]any) {
		object["spec"].(map[string]any)["providers"] = map[string]any{
			"claude": map[string]any{"type": "anthropic", "serveAllModels": true},
		}
	}))

	t.Run("unary", func(t *testing.T) {
		response := serveCatalogResponses(t, h, parent, `{"model":"claude/org/new","input":"hi","store":false,"max_output_tokens":16}`, nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), `"object":"response"`)
		assert.Contains(t, response.Body.String(), `"status":"completed"`)
		keys, _ := native.nativeCalls()
		require.NotEmpty(t, keys)
		assert.Equal(t, string(parent.DecryptedSecureValues["claude"]), keys[len(keys)-1])
	})

	t.Run("streaming", func(t *testing.T) {
		response := serveCatalogResponses(t, h, parent, `{"model":"claude/org/new","input":"hi","store":false,"stream":true,"max_output_tokens":16}`, nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
		out := response.Body.String()
		created, delta, completed := strings.Index(out, "event: response.created"), strings.Index(out, "event: response.output_text.delta"), strings.Index(out, "event: response.completed")
		require.True(t, created >= 0 && delta > created && completed > delta, out)
	})

	t.Run("store must be false", func(t *testing.T) {
		before := native.requests.Load()
		response := serveCatalogResponses(t, h, parent, `{"model":"claude/org/new","input":"hi"}`, nil)
		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Contains(t, response.Body.String(), `"param":"store"`)
		assert.Equal(t, before, native.requests.Load())
	})
}

func TestCatalogResponses_InboundCredentialStaysInbound(t *testing.T) {
	const inbound = "inbound-bearer-sentinel"
	h := newHarness(t, platformhost.TopologyCloud)
	native := newFakeAnthropic(t)
	useNativeAnthropic(t, native)
	parent := testCatalogInfo(testCatalogParent(t, func(object map[string]any) {
		object["spec"].(map[string]any)["providers"] = map[string]any{
			"claude": map[string]any{"type": "anthropic", "serveAllModels": true},
		}
	}))
	response := serveCatalogResponses(t, h, parent, `{"model":"claude/org/new","input":"hi","store":false,"max_output_tokens":16}`, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+inbound)
		r.Header.Set("X-Api-Key", inbound)
	})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NotEmpty(t, native.recorded())
	for _, value := range native.recorded() {
		assert.NotContains(t, value, inbound)
	}
}
