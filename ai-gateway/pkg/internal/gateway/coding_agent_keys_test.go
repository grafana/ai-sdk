package gateway

import (
	"encoding/json"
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

const (
	testCodingAgentRolePath = "/api/access-control/roles"
	testCodingAgentInvoker  = `{"name":"fixed:aigateway.ext.grafana.app:aigateway:modelinvoker","uid":"95dc7d75-e971-4fdf-a827-7fa3f1234650","global":true}`
	testCodingAgentAccess   = `{"name":"plugins:grafana-aigateway-app:coding-agent-access","uid":"synthetic-plugin-uid","hidden":true}`
	testCodingAgentRoleList = `[` + testCodingAgentAccess + `,` + testCodingAgentInvoker + `]`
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
		{request: "GET " + testCodingAgentRolePath, response: testCodingAgentRoleList},
		{request: "POST " + roles, response: `{}`, body: `{"roleUid":"95dc7d75-e971-4fdf-a827-7fa3f1234650"}`},
		{request: "POST " + roles, response: `{}`, body: `{"roleUid":"synthetic-plugin-uid"}`},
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
		if (r.URL.Path == roles || r.URL.Path == testCodingAgentRolePath) && r.Method == http.MethodGet {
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
	logs := h.logs.String()
	assert.NotContains(t, logs, "synthetic-new-key")
	assert.NotContains(t, logs, "synthetic-issuer-details")
	assert.Equal(t, 1, strings.Count(logs, `"level":"INFO","msg":"coding agent key created","actor":"user:alice","namespace":"default","account":"coding-agent-alice"`))
	assert.Equal(t, 2, strings.Count(logs, `"level":"INFO","msg":"coding agent key revoked","actor":"user:alice","namespace":"default","account":"coding-agent-alice"`))
}

func TestGateway_CodingAgentKeyFailureLogs(t *testing.T) {
	const (
		profile   = "GET /api/user"
		lookup    = "GET /instances/1"
		exchange  = "POST /exchange"
		search    = "GET /api/serviceaccounts/search"
		create    = "POST /api/serviceaccounts"
		roles     = "/api/access-control/users/7/roles"
		tokens    = "/api/serviceaccounts/7/tokens"
		account   = `{"id":7,"name":"coding-agent-alice","role":"None"}`
		canary    = "synthetic-must-not-log"
		payload   = "diagnostic-body-must-not-log"
		errorBody = `{"message":"` + payload + `","error":"` + payload + ` ` + canary + `","traceID":"` + canary + `"}`
	)
	for _, tc := range []struct {
		step, operation, method, upstreamRequest   string
		upstreamStatus, responseStatus, occurrence int
		responseBody, code                         string
	}{
		{step: "lookup_stack", operation: "view", method: "GET", upstreamRequest: lookup, upstreamStatus: 403},
		{step: "exchange_token", operation: "create", method: "POST", upstreamRequest: exchange, upstreamStatus: 401},
		{step: "get_issuer_org", operation: "view", method: "GET", upstreamRequest: profile, upstreamStatus: 500},
		{step: "resolve_issuer", operation: "create", method: "POST", upstreamRequest: profile, responseStatus: 403, responseBody: `{"orgId":2}`, code: "permission_denied"},
		{step: "find_account", operation: "view", method: "GET", upstreamRequest: search, upstreamStatus: 401},
		{step: "create_account", operation: "create", method: "POST", upstreamRequest: create, upstreamStatus: 403},
		{step: "validate_account", operation: "create", method: "POST", upstreamRequest: search, responseStatus: 409, responseBody: `{"totalCount":1,"serviceAccounts":[{"id":7,"name":"coding-agent-alice","role":"Editor"}]}`, code: "account_unusable"},
		{step: "list_roles", operation: "create", method: "POST", upstreamRequest: "GET " + roles, upstreamStatus: 500},
		{step: "list_roles", operation: "view", method: "GET", upstreamRequest: "GET " + roles, upstreamStatus: 404, responseStatus: 501, code: "unsupported"},
		{step: "list_roles", operation: "view", method: "GET", upstreamRequest: "GET " + roles, upstreamStatus: 403, responseStatus: 501, responseBody: `{"message":"Unlicensed","traceID":"` + canary + `"}`, code: "unsupported"},
		{step: "validate_roles", operation: "revoke", method: "DELETE", upstreamRequest: "GET " + roles, responseStatus: 409, responseBody: `[{"name":"custom:unexpected"}]`, code: "account_unusable"},
		{step: "resolve_role_uids", operation: "create", method: "POST", upstreamRequest: "GET " + testCodingAgentRolePath, upstreamStatus: 403},
		{step: "resolve_role_uids", operation: "create", method: "POST", upstreamRequest: "GET " + testCodingAgentRolePath,
			responseBody: `[` + testCodingAgentInvoker + `,{"name":"plugins:grafana-aigateway-app:coding-agent-access-extra","uid":"wrong"}]`},
		{step: "add_model_invoker_role", operation: "create", method: "POST", upstreamRequest: "POST " + roles, upstreamStatus: 403},
		{step: "add_app_access_role", operation: "create", method: "POST", upstreamRequest: "POST " + roles, upstreamStatus: 403, occurrence: 2},
		{step: "list_tokens", operation: "view", method: "GET", upstreamRequest: "GET " + tokens, upstreamStatus: 500},
		{step: "delete_token", operation: "revoke", method: "DELETE", upstreamRequest: "DELETE " + tokens + "/9", upstreamStatus: 403},
		{step: "create_token", operation: "create", method: "POST", upstreamRequest: "POST " + tokens, upstreamStatus: 201, responseBody: `{"id":10,"key":"` + canary + `","message":"` + payload + `"}`},
	} {
		t.Run(tc.step+"/"+http.StatusText(tc.upstreamStatus)+"/"+tc.operation, func(t *testing.T) {
			var hits atomic.Int32
			grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				request := r.Method + " " + r.URL.Path
				if tc.step == "resolve_role_uids" && (r.Method != http.MethodGet || r.URL.Path == tokens) {
					t.Errorf("unexpected request while role UIDs cannot be resolved: %s", request)
				}
				if request == tc.upstreamRequest && hits.Add(1) >= max(1, int32(tc.occurrence)) {
					if tc.upstreamStatus != 0 {
						w.WriteHeader(tc.upstreamStatus)
					}
					body := tc.responseBody
					if body == "" {
						body = errorBody
					}
					_, _ = io.WriteString(w, body)
					return
				}
				status, body := http.StatusOK, `{}`
				switch request {
				case lookup:
					body = `{"url":"https://stack.example"}`
				case profile:
					body = `{"orgId":1}`
				case search:
					body = `{"totalCount":1,"serviceAccounts":[` + account + `]}`
					if tc.upstreamRequest == create {
						body = `{"serviceAccounts":[]}`
					}
				case create:
					status, body = http.StatusCreated, account
				case "GET " + roles:
					body = `[]`
				case "GET " + testCodingAgentRolePath:
					body = testCodingAgentRoleList
				case "POST " + roles, "DELETE " + tokens + "/9":
				case "GET " + tokens:
					body = `[{"id":9,"created":"2026-10-01T12:04:00Z"}]`
				default:
					t.Errorf("unexpected upstream request: %s", request)
					status = http.StatusInternalServerError
				}
				w.WriteHeader(status)
				_, _ = io.WriteString(w, body)
			}))
			defer grafana.Close()
			topology, ns := platformhost.TopologySelfHosted, "default"
			env := map[string]string{"GF_APP_URL": grafana.URL, "GF_PLUGIN_APP_CLIENT_SECRET": "synthetic-managed"}
			if tc.upstreamRequest == lookup || tc.upstreamRequest == exchange {
				topology, ns = platformhost.TopologyCloud, testNamespace
				env = map[string]string{
					"GF_PLUGIN_GRAFANA_COM_API_URL": grafana.URL, "GF_PLUGIN_GRAFANA_COM_API_TOKEN": "synthetic-lookup",
					"GF_API_ACCESS_TOKEN_EXCHANGE_URL": grafana.URL + "/exchange", "GF_API_ACCESS_CAP_TOKEN": "synthetic-cap",
				}
			}
			h := newHarnessWithOptions(t, topology, harnessOptions{env: env})
			url := strings.Replace(h.url("coding-agent-keys"), "/namespaces/"+testNamespace+"/", "/namespaces/"+ns+"/", 1)
			req, err := http.NewRequestWithContext(t.Context(), tc.method, url, nil)
			require.NoError(t, err)
			session(h.host.AddSession(types.TypeUser, "alice", ns))(req)
			logStart := len(h.logs.String())
			status, body := do(t, req)
			wantStatus, code := tc.responseStatus, tc.code
			if wantStatus == 0 {
				wantStatus, code = http.StatusBadGateway, "grafana_error"
			}
			assert.Equal(t, wantStatus, status)
			assert.Contains(t, body, `"code":"`+code+`"`)
			assert.GreaterOrEqual(t, hits.Load(), max(1, int32(tc.occurrence)))

			logs := h.logs.String()[logStart:]
			assert.NotContains(t, logs, canary)
			assert.NotContains(t, logs, payload)
			assert.NotContains(t, logs, "coding agent key created")
			assert.NotContains(t, logs, "coding agent key revoked")
			var warnings []map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
				var entry map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &entry))
				if entry["level"] == "WARN" {
					delete(entry, "time")
					warnings = append(warnings, entry)
				}
			}
			want := map[string]any{
				"level": "WARN", "msg": "coding agent key operation failed", "actor": "user:alice",
				"namespace": ns, "operation": tc.operation, "step": tc.step, "response_status": float64(wantStatus),
			}
			if tc.upstreamStatus != 0 && tc.upstreamRequest != exchange {
				want["upstream_status"] = float64(tc.upstreamStatus)
			}
			assert.Equal(t, []map[string]any{want}, warnings)
		})
	}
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
