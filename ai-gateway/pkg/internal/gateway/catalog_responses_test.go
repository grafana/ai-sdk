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
		name   string
		caller bodyTestCaller
		parent func() *resource.RouteRequestInfo
		method string
		path   string
		status int
		code   string
		unread bool
	}{
		{name: "missing parent", caller: bodyBYOKCaller, status: 500, code: "internal_error", unread: true},
		{name: "refused caller", caller: bodyRefusedCaller, parent: parent, status: 403, code: "permission_denied", unread: true},
		{name: "missing decrypted key", caller: bodyBYOKCaller, parent: func() *resource.RouteRequestInfo {
			info := parent()
			info.DecryptedSecureValues = nil
			return info
		}, status: 424, code: "failed_dependency"},
		{name: "unlisted endpoint", caller: bodyBYOKCaller, path: "/modelcatalogs/" + testCatalogName + "/responses", status: 404, unread: true},
		{name: "undeclared method", caller: bodyBYOKCaller, method: http.MethodGet, status: http.StatusMethodNotAllowed, unread: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method, path := tc.method, tc.path
			if method == "" {
				method = http.MethodPost
			}
			if path == "" {
				path = catalogResponsesPath
			}
			request := callerRequest(tc.caller, method, path, strings.NewReader(`{"model":"public","input":"hi","store":false}`))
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
			if tc.code != "" {
				require.Contains(t, response.Body.String(), `"code":"`+tc.code+`"`)
				assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
			}
			if tc.unread {
				assert.Zero(t, counter.reads.Load())
			}
			assert.Zero(t, native.requests.Load())
		})
	}
}
