package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestGateway_CodingAgentKeyManagement(t *testing.T) {
	const (
		search         = "/api/serviceaccounts/search"
		roles          = "/api/access-control/users/7/roles"
		tokens         = "/api/serviceaccounts/7/tokens"
		noAccount      = `{"serviceAccounts":[]}`
		account        = `{"id":7,"name":"coding-agent-alice","role":"None"}`
		found          = `{"totalCount":1,"serviceAccounts":[` + account + `]}`
		foundDisabled  = `{"totalCount":1,"serviceAccounts":[{"id":7,"name":"coding-agent-alice","role":"None","isDisabled":true}]}`
		foundWrongRole = `{"totalCount":1,"serviceAccounts":[{"id":7,"name":"coding-agent-alice","role":"Editor"}]}`
		unusable       = `{"code":"account_unusable","message":"the coding-agent service account cannot be used for this operation"}`
		list           = `[{"id":9,"created":"2026-10-01T12:04:00Z"}]`
	)
	steps := []struct {
		request, response, body string
		status                  int
	}{
		{request: "GET /api/user", response: `{"orgId":1}`},
		{request: "GET " + search, response: noAccount},
		{request: "GET " + search, response: noAccount},
		{request: "POST /api/serviceaccounts", response: account, body: `{"name":"coding-agent-alice","role":"None"}`, status: 201},
		{request: "GET " + roles, response: `[]`},
		{request: "POST " + roles, response: `{}`, body: `{"roleUid":"fixed_o0IJLvLYnNCPsE4VEuV2oFTJDQg"}`},
		{request: "POST " + roles, response: `{}`, body: `{"roleUid":"plugins_j_fwdfE6hOBNgLvVGLUC2kEvR40"}`},
		{request: "GET " + tokens, response: `[]`},
		{request: "POST " + tokens, response: `{"id":9,"key":"synthetic-new-key"}`},
		{request: "GET " + search, response: found},
		{request: "GET " + roles, response: `[{"name":"custom:unexpected","hidden":true}]`},
		{request: "GET " + search, response: foundDisabled},
		{request: "GET " + search, response: foundDisabled},
		{request: "GET " + roles, response: `[{"name":"fixed:aigateway.ext.grafana.app:aigateway:modelinvoker"}]`},
		{request: "GET " + tokens, response: list},
		{request: "GET " + search, response: foundDisabled},
		{request: "GET " + roles, response: `[]`},
		{request: "GET " + tokens, response: list},
		{request: "DELETE " + tokens + "/9", response: `{}`},
		{request: "GET " + search, response: found},
		{request: "GET " + roles, response: `[]`},
		{request: "GET " + tokens, response: `[]`},
		{request: "GET " + search, response: foundWrongRole},
		{request: "GET " + search, status: 500, response: `{"message":"synthetic-issuer-details"}`},
	}
	var calls atomic.Int32
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(calls.Add(1)) - 1
		if !assert.Less(t, index, len(steps), "%s %s", r.Method, r.URL.Path) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		step := steps[index]
		assert.Equal(t, step.request, r.Method+" "+r.URL.Path)
		assert.Equal(t, "Bearer synthetic-managed", r.Header.Get("Authorization"))
		if r.URL.Path == search {
			assert.Equal(t, "coding-agent-alice", r.URL.Query().Get("query"))
		}
		if r.URL.Path == roles && r.Method == http.MethodGet {
			assert.Equal(t, "true", r.URL.Query().Get("includeHidden"))
		}
		if step.body != "" {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, step.body, string(body))
		}
		w.Header().Set("Content-Type", "application/json")
		if step.status != 0 {
			w.WriteHeader(step.status)
		}
		_, _ = io.WriteString(w, step.response)
	}))
	defer grafana.Close()
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: map[string]string{
		"GF_APP_URL": grafana.URL, "GF_PLUGIN_APP_CLIENT_SECRET": "synthetic-managed",
	}})
	url := strings.Replace(h.url("coding-agent-keys"), "/namespaces/"+testNamespace+"/", "/namespaces/default/", 1)
	user := session(h.host.AddSession(types.TypeUser, "alice", "default"))
	for _, tc := range []struct {
		method, body string
		status       int
	}{
		{http.MethodGet, `{"key":null}`, 200},
		{http.MethodPost, `{"token":"synthetic-new-key"}`, 201},
		{http.MethodPost, unusable, 409},
		{http.MethodPost, unusable, 409},
		{http.MethodGet, `{"key":{"createdAt":"2026-10-01T12:04:00Z","lastUsedAt":null}}`, 200},
		{http.MethodDelete, "", 204},
		{http.MethodDelete, "", 204},
		{http.MethodPost, unusable, 409},
		{http.MethodPost, `{"code":"grafana_error","message":"Grafana could not manage the coding-agent key"}`, 502},
	} {
		request, err := http.NewRequestWithContext(t.Context(), tc.method, url+"?user=bob&accountId=42", nil)
		require.NoError(t, err)
		user(request)
		resp, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		require.NoError(t, err)
		assert.Equal(t, tc.status, resp.StatusCode)
		if tc.body == "" {
			assert.Empty(t, body)
		} else {
			assert.JSONEq(t, tc.body, string(body))
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
		}
	}
	assert.EqualValues(t, len(steps), calls.Load())
	assert.NotContains(t, h.logs.String(), "synthetic-new-key")
}

func TestGateway_CodingAgentKeysWithoutIssuer(t *testing.T) {
	const (
		rootEnv  = "GF_PLUGIN_GRAFANA_COM_API_URL"
		tokenEnv = "GF_PLUGIN_GRAFANA_COM_API_TOKEN"
		proxy    = "http://proxy.example/api"
		token    = "synthetic-lookup-credential"
		warning  = "cloud coding-agent key issuance unavailable"
	)
	for _, tc := range []struct {
		name     string
		topology platformhost.Topology
		env      map[string]string
		reason   string
	}{
		{name: "cloud without configuration", topology: platformhost.TopologyCloud, reason: "missing or invalid Grafana.com API URL"},
		{name: "invalid Cloud lookup URL", topology: platformhost.TopologyCloud, reason: "missing or invalid Grafana.com API URL", env: map[string]string{
			rootEnv: proxy + "?unexpected", tokenEnv: token,
		}},
		{name: "missing Cloud lookup token", topology: platformhost.TopologyCloud, reason: "missing Grafana.com API token", env: map[string]string{
			rootEnv: proxy,
		}},
		{name: "missing Cloud exchange configuration", topology: platformhost.TopologyCloud, reason: "invalid token exchange configuration", env: map[string]string{
			rootEnv: proxy, tokenEnv: token,
		}},
		{name: "OSS even with managed credentials", topology: platformhost.TopologySelfHosted, env: map[string]string{
			"GF_EDITION": "Open Source", "GF_APP_URL": "http://unused.example", "GF_PLUGIN_APP_CLIENT_SECRET": "synthetic-managed",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWithOptions(t, tc.topology, harnessOptions{env: tc.env})
			if tc.reason != "" {
				assert.Contains(t, h.logs.String(), `"level":"WARN","msg":"`+warning+`","reason":"`+tc.reason+`"`)
			}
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
			logs := h.logs.String()
			wantWarnings := 0
			if tc.reason != "" {
				wantWarnings = 1
			}
			assert.Equal(t, wantWarnings, strings.Count(logs, warning))
			assert.NotContains(t, logs, proxy)
			assert.NotContains(t, logs, token)
		})
	}
}
