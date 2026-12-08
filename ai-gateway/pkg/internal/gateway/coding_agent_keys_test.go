package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestGateway_CodingAgentKeysWithoutIssuer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		topology platformhost.Topology
		env      map[string]string
	}{
		{name: "cloud without configuration", topology: platformhost.TopologyCloud},
		{name: "OSS even with managed credentials", topology: platformhost.TopologySelfHosted, env: map[string]string{
			"GF_EDITION": "Open Source", "GF_APP_URL": "http://unused.example", "GF_PLUGIN_APP_CLIENT_SECRET": "synthetic-managed",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWithOptions(t, tc.topology, harnessOptions{env: tc.env})
			name := strings.TrimPrefix(codingAgentKeysPath, "/")
			user := session(h.host.AddSession(types.TypeUser, "user-uid", testNamespace))
			account := bearer(h.host.AddServiceAccount("account-uid", testNamespace))
			service := accessToken(h.serviceToken(t, testInternalService))
			for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
				for _, caller := range []struct {
					auth   credential
					status int
					code   string
				}{
					{user, http.StatusNotImplemented, "unsupported"},
					{account, http.StatusForbidden, "permission_denied"},
					{service, http.StatusForbidden, "permission_denied"},
				} {
					request, err := http.NewRequestWithContext(t.Context(), method, h.url(name), nil)
					require.NoError(t, err)
					caller.auth(request)
					status, body := do(t, request)
					assert.Equal(t, caller.status, status, "%s: %s", method, body)
					assert.Contains(t, body, `"code":"`+caller.code+`"`)
				}
			}
		})
	}
}
