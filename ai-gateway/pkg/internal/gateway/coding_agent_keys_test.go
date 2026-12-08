package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi/grafanafake"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const (
	keysManagedToken = "managed-token-for-key-tests"
	keysCAPToken     = "cap-token-for-key-tests"
	keysAccessToken  = "exchanged-access-token-for-key-tests"
)

type keysClient struct {
	t *testing.T
	h *harness
}

func (c keysClient) send(method, route, body string, auth credential) (int, http.Header, map[string]any) {
	c.t.Helper()
	return c.sendAt(c.h.url(route), method, body, auth)
}

func (c keysClient) sendAt(target, method, body string, auth credential) (int, http.Header, map[string]any) {
	c.t.Helper()
	request, err := http.NewRequestWithContext(c.t.Context(), method, target, strings.NewReader(body))
	require.NoError(c.t, err)
	request.Header.Set("Content-Type", "application/json")
	auth(request)
	response, err := http.DefaultClient.Do(request)
	require.NoError(c.t, err)
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	require.NoError(c.t, err)
	var decoded map[string]any
	if strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		require.NoError(c.t, json.Unmarshal(raw, &decoded), string(raw))
	}
	return response.StatusCode, response.Header, decoded
}

func selfHostedKeys(t *testing.T, configure func(*grafanafake.Grafana)) (*harness, *grafanafake.Grafana, keysClient) {
	t.Helper()
	fake := grafanafake.New(t, keysManagedToken, 1)
	if configure != nil {
		configure(fake)
	}
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: map[string]string{
		"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken,
		"GF_APP_URL":                  fake.URL(),
	}})
	return h, fake, keysClient{t: t, h: h}
}

func keyRoles() []string { return codingagentkeys.NewRoles(PluginID, manifestGroup()).Names() }

func manifestGroup() string { return manifestdata.LocalManifest().ManifestData.Group }

func TestCodingAgentKeys_UserCreatesListsAndRevokesOwnKeys(t *testing.T) {
	h, fake, client := selfHostedKeys(t, nil)
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
	bob := session(h.host.AddSession(types.TypeUser, "bob", testNamespace))

	status, header, created := client.send(http.MethodPost, "coding-agent-keys", `{}`, alice)
	require.Equal(t, http.StatusCreated, status, created)
	assert.Equal(t, "no-store", header.Get("Cache-Control"))
	key, _ := created["key"].(string)
	require.True(t, strings.HasPrefix(key, "glsa_"))
	assert.ElementsMatch(t, []string{"id", "createdAt", "lastUsedAt", "expiresAt", "expired", "key", "serviceAccount"}, mapKeys(created), "a key is not tied to an agent")
	assert.Equal(t, "coding-agent-alice", created["serviceAccount"])
	assert.Nil(t, created["expiresAt"])
	id, _ := created["id"].(string)
	require.NotEmpty(t, id)

	account := fake.Accounts()["coding-agent-alice"]
	assert.Equal(t, "None", account.Role)
	assert.ElementsMatch(t, keyRoles(), account.Roles)
	assert.True(t, fake.Authenticates(key))

	status, header, listed := client.send(http.MethodGet, "coding-agent-keys", "", alice)
	require.Equal(t, http.StatusOK, status, listed)
	assert.Equal(t, "no-store", header.Get("Cache-Control"))
	keys := listed["keys"].([]any)
	require.Len(t, keys, 1)
	entry := keys[0].(map[string]any)
	assert.Equal(t, id, entry["id"])
	assert.ElementsMatch(t, []string{"id", "createdAt", "lastUsedAt", "expiresAt", "expired"}, mapKeys(entry), "the secret is shown once and no agent is named")
	assert.NotContains(t, entry, "key")
	assert.Contains(t, entry, "createdAt")
	assert.Contains(t, entry, "lastUsedAt")
	assert.Equal(t, false, entry["expired"])
	assert.ElementsMatch(t, []string{"keys", "limits", "creation"}, mapKeys(listed))
	assert.Equal(t, map[string]any{"maxKeys": 10.0, "maxExpiryDays": 365.0, "maxCreationsPerWindow": 10.0, "creationWindowMinutes": 60.0}, listed["limits"])
	assert.Equal(t, map[string]any{"available": true}, listed["creation"])

	status, _, bobsList := client.send(http.MethodGet, "coding-agent-keys", "", bob)
	require.Equal(t, http.StatusOK, status)
	assert.Empty(t, bobsList["keys"], "another user sees none of alice's keys")
	status, _, document := client.send(http.MethodDelete, "coding-agent-keys/"+id, "", bob)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "not_found", document["type"])
	assert.True(t, fake.Authenticates(key), "alice's key survives bob's attempt")

	status, header, _ = client.send(http.MethodDelete, "coding-agent-keys/"+id, "", alice)
	assert.Equal(t, http.StatusNoContent, status)
	assert.Equal(t, "no-store", header.Get("Cache-Control"))
	assert.False(t, fake.Authenticates(key), "a revoked key is refused")
	status, _, _ = client.send(http.MethodDelete, "coding-agent-keys/"+id, "", alice)
	assert.Equal(t, http.StatusNotFound, status)
	_, _, listed = client.send(http.MethodGet, "coding-agent-keys", "", alice)
	assert.Empty(t, listed["keys"])

	for _, private := range []string{key, keysManagedToken} {
		assert.NotContains(t, h.logs.String(), private, "no credential is logged")
		assert.NotContains(t, h.metrics(t), private)
	}
	assert.Contains(t, h.logs.String(), `"event":"coding_agent_key_created"`)
	assert.Contains(t, h.logs.String(), `"actor":"user:alice"`)
	assert.Contains(t, h.logs.String(), `"event":"coding_agent_key_revoked"`)
	assert.Contains(t, h.logs.String(), `"route":"coding_agent_keys_create"`)
	assert.Contains(t, h.logs.String(), `"access":"key-management"`)
}

func TestCodingAgentKeys_ExpiryChoice(t *testing.T) {
	h, fake, client := selfHostedKeys(t, nil)
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
	status, _, created := client.send(http.MethodPost, "coding-agent-keys", `{"expiresInDays":30}`, alice)
	require.Equal(t, http.StatusCreated, status, created)
	assert.NotNil(t, created["expiresAt"])
	tokens := fake.Tokens("coding-agent-alice")
	require.Len(t, tokens, 1)
	assert.NotNil(t, tokens[0].Expiration)

	for name, body := range map[string]string{
		"zero days":        `{"expiresInDays":0}`,
		"negative":         `{"expiresInDays":-1}`,
		"past the maximum": `{"expiresInDays":366}`,
		"not whole":        `{"expiresInDays":1.5}`,
		"not a number":     `{"expiresInDays":"30"}`,
		"not JSON":         `expiresInDays=30`,
		"whitespace only":  ` `,
		"null":             `null`,
		"an array":         `[]`,
		"after the object": `{} x`,
		"two objects":      `{}{}`,
	} {
		t.Run(name, func(t *testing.T) {
			status, _, document := client.send(http.MethodPost, "coding-agent-keys", body, alice)
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, "invalid_request", document["type"])
		})
	}
	status, _, document := client.send(http.MethodPost, "coding-agent-keys", `{"extra":"`+strings.Repeat("x", 8<<10)+`"}`, alice)
	assert.Equal(t, http.StatusBadRequest, status, "a body past the bound is refused")
	assert.Equal(t, "invalid_request", document["type"])
	assert.Len(t, fake.Tokens("coding-agent-alice"), 1, "no refused request creates a key")

	for name, body := range map[string]string{"empty body": ``, "empty object": `{}`} {
		t.Run(name+" creates a key that does not expire", func(t *testing.T) {
			status, _, created := client.send(http.MethodPost, "coding-agent-keys", body, alice)
			require.Equal(t, http.StatusCreated, status, created)
			assert.Nil(t, created["expiresAt"])
		})
	}
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

func TestCodingAgentKeys_CreateRequiresAJSONBody(t *testing.T) {
	h, fake, _ := selfHostedKeys(t, nil)
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data", "application/jsonp"} {
		t.Run(contentType, func(t *testing.T) {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url("coding-agent-keys"), strings.NewReader(`{}`))
			require.NoError(t, err)
			if contentType != "" {
				request.Header.Set("Content-Type", contentType)
			}
			alice(request)
			response, err := http.DefaultClient.Do(request)
			require.NoError(t, err)
			_ = response.Body.Close()
			assert.Equal(t, http.StatusUnsupportedMediaType, response.StatusCode, "a cross-site form post cannot create a key")
		})
	}
	assert.Empty(t, fake.Accounts())
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url("coding-agent-keys"), strings.NewReader(`{}`))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	alice(request)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusCreated, response.StatusCode, "a charset parameter is fine")
}

func TestCodingAgentKeys_RefuseEveryCallerThatIsNotAUser(t *testing.T) {
	h, fake, client := selfHostedKeys(t, nil)
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
	status, _, created := client.send(http.MethodPost, "coding-agent-keys", `{}`, alice)
	require.Equal(t, http.StatusCreated, status, created)
	id := created["id"].(string)
	calls := len(fake.Calls())

	serviceAccount := bearer(h.host.AddServiceAccount("coding-agent-alice", testNamespace))
	anonymous := session(h.host.AddSession(types.TypeAnonymous, "anon", testNamespace))
	for name, auth := range map[string]credential{"a service account, such as an issued key": serviceAccount, "an anonymous viewer": anonymous} {
		for _, call := range []struct{ method, route, body string }{
			{http.MethodGet, "coding-agent-keys", ""},
			{http.MethodPost, "coding-agent-keys", `{}`},
			{http.MethodDelete, "coding-agent-keys/" + id, ""},
		} {
			t.Run(name+" "+call.method, func(t *testing.T) {
				status, _, document := client.send(call.method, call.route, call.body, auth)
				assert.Equal(t, http.StatusForbidden, status)
				assert.Equal(t, "forbidden", document["type"])
			})
		}
	}
	assert.Len(t, fake.Calls(), calls, "a refused caller reaches Grafana with nothing")
	assert.Len(t, fake.Tokens("coding-agent-alice"), 1)
	assert.Contains(t, h.logs.String(), `"access":"refused"`)

	status, _, _ = client.send(http.MethodGet, "coding-agent-keys", "", func(*http.Request) {})
	assert.Equal(t, http.StatusUnauthorized, status, "no credential")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodHead, h.url("coding-agent-keys"), nil)
	require.NoError(t, err)
	alice(request)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusMethodNotAllowed, response.StatusCode)
}

func TestCodingAgentKeys_RefuseNamespacesOtherThanTheManagedAccountsOrganization(t *testing.T) {
	h, fake, client := selfHostedKeys(t, nil)
	other := session(h.host.AddSession(types.TypeUser, "alice", "org-2"))
	target := func(route string) string {
		return h.server.URL + strings.Replace(RoutePrefix(), "{namespace}", "org-2", 1) + "/" + route
	}
	status, _, document := client.sendAt(target("coding-agent-keys"), http.MethodPost, `{}`, other)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "forbidden", document["type"])
	status, _, document = client.sendAt(target("coding-agent-keys/5"), http.MethodDelete, "", other)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "forbidden", document["type"])
	status, _, listed := client.sendAt(target("coding-agent-keys"), http.MethodGet, "", other)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, map[string]any{"available": false, "reason": "namespace_not_served"}, listed["creation"])
	assert.Empty(t, fake.Accounts())
	for _, call := range fake.Calls() {
		assert.Equal(t, "GET /api/user", call, "only the organization lookup reaches Grafana")
	}
}

func TestCodingAgentKeys_AreUnsupportedWhereGrafanaCannotAssignRoles(t *testing.T) {
	h, fake, client := selfHostedKeys(t, func(fake *grafanafake.Grafana) { fake.NoRoleAssignment = true })
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
	status, _, document := client.send(http.MethodPost, "coding-agent-keys", `{}`, alice)
	assert.Equal(t, http.StatusNotImplemented, status)
	assert.Equal(t, "unsupported", document["type"])
	assert.Equal(t, "no_role_assignment", document["reason"])
	assert.Empty(t, fake.Accounts(), "nothing is created")

	status, _, listed := client.send(http.MethodGet, "coding-agent-keys", "", alice)
	require.Equal(t, http.StatusOK, status)
	assert.Empty(t, listed["keys"])
	assert.Equal(t, map[string]any{"available": false, "reason": "no_role_assignment"}, listed["creation"])
	assert.Empty(t, fake.Accounts())
}

func TestCodingAgentKeys_AreUnsupportedWithoutGrafanaCredentials(t *testing.T) {
	for name, tc := range map[string]struct {
		topology platformhost.Topology
		env      map[string]string
	}{
		"self-hosted without the managed account": {topology: platformhost.TopologySelfHosted},
		"self-hosted with an invalid Grafana URL": {topology: platformhost.TopologySelfHosted, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken, "GF_APP_URL": "not a url"}},
		"cloud with the access policy but no API URL": {topology: platformhost.TopologyCloud, env: map[string]string{
			"GF_API_ACCESS_CAP_TOKEN": keysCAPToken, "GF_API_ACCESS_TOKEN_EXCHANGE_URL": "http://127.0.0.1:1/exchange", "GF_API_ACCESS_ROUTER_URL": "https://router.example.com",
		}},
		"cloud with the managed account but no API URL": {topology: platformhost.TopologyCloud, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken, "GF_APP_URL": "https://grafana.example.com"}},
		"cloud with the API URL but no access policy":   {topology: platformhost.TopologyCloud, env: map[string]string{"GF_PLUGIN_GRAFANA_API_URL": "https://grafana.example.com"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWithOptions(t, tc.topology, harnessOptions{env: tc.env})
			client := keysClient{t: t, h: h}
			alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))
			status, _, document := client.send(http.MethodPost, "coding-agent-keys", `{}`, alice)
			assert.Equal(t, http.StatusNotImplemented, status)
			assert.Equal(t, "unsupported", document["type"])
			assert.Equal(t, "not_configured", document["reason"])
			status, _, listed := client.send(http.MethodGet, "coding-agent-keys", "", alice)
			require.Equal(t, http.StatusOK, status)
			assert.Equal(t, map[string]any{"available": false, "reason": "not_configured"}, listed["creation"])
			status, _, document = client.send(http.MethodDelete, "coding-agent-keys/5", "", alice)
			assert.Equal(t, http.StatusNotImplemented, status)
			assert.Equal(t, "unsupported", document["type"])
			assert.Contains(t, h.logs.String(), "coding agent keys are unsupported")
			for _, private := range []string{keysManagedToken, keysCAPToken} {
				assert.NotContains(t, h.logs.String(), private)
			}
		})
	}
}

func TestCodingAgentKeys_CloudIssuesThroughTheAccessPolicyOnlyWhenConfigured(t *testing.T) {
	fake := grafanafake.New(t, "", 1)
	fake.AccessToken = keysAccessToken
	var exchanges []string
	exchange := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Namespace string   `json:"namespace"`
			Audiences []string `json:"audiences"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		assert.Equal(t, "Bearer "+keysCAPToken, r.Header.Get("Authorization"))
		exchanges = append(exchanges, request.Namespace+" "+strings.Join(request.Audiences, ","))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":{"token":"`+keysAccessToken+`"}}`)
	}))
	defer exchange.Close()
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_GRAFANA_API_URL":          fake.URL(),
		"GF_API_ACCESS_CAP_TOKEN":            keysCAPToken,
		"GF_API_ACCESS_TOKEN_EXCHANGE_URL":   exchange.URL,
		"GF_PLUGIN_ACCESS_INTERNAL_SERVICES": testInternalService,
	}})
	client := keysClient{t: t, h: h}
	alice := session(h.host.AddSession(types.TypeUser, "alice", testNamespace))

	status, _, created := client.send(http.MethodPost, "coding-agent-keys", `{"expiresInDays":90}`, alice)
	require.Equal(t, http.StatusCreated, status, created)
	key := created["key"].(string)
	assert.True(t, fake.Authenticates(key))
	account := fake.Accounts()["coding-agent-alice"]
	assert.Equal(t, "None", account.Role)
	assert.ElementsMatch(t, keyRoles(), account.Roles)
	require.NotEmpty(t, exchanges)
	for _, exchanged := range exchanges {
		assert.Equal(t, testNamespace+" grafana", exchanged, "one token per stack, for the Grafana API")
	}
	for _, private := range []string{key, keysCAPToken, keysAccessToken} {
		assert.NotContains(t, h.logs.String(), private)
	}
	status, _, listed := client.send(http.MethodGet, "coding-agent-keys", "", alice)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, listed["keys"], 1)

	t.Run("a namespace that is not a stack", func(t *testing.T) {
		before := len(exchanges)
		other := session(h.host.AddSession(types.TypeUser, "alice", "org-2"))
		target := h.server.URL + strings.Replace(RoutePrefix(), "{namespace}", "org-2", 1) + "/coding-agent-keys"
		status, _, _ := client.sendAt(target, http.MethodPost, `{}`, other)
		assert.Equal(t, http.StatusForbidden, status)
		assert.Len(t, exchanges, before, "no token is exchanged for it")
	})
}

func TestKeyIssuerSelection(t *testing.T) {
	selfHosted := config.Settings{}
	selfHosted.Access.Mode = "self-hosted"
	cloud := config.Settings{}
	cloud.Access.Mode = "cloud"
	cloudConfigured := cloud
	cloudConfigured.GrafanaAPIURL = "https://grafana.example.com"
	override := selfHosted
	override.GrafanaAPIURL = "http://grafana.internal:3000"
	env := func(values map[string]string) config.LookupEnv {
		return func(name string) (string, bool) {
			value, ok := values[name]
			return value, ok
		}
	}
	cloudEnv := map[string]string{"GF_API_ACCESS_CAP_TOKEN": keysCAPToken, "GF_API_ACCESS_TOKEN_EXCHANGE_URL": "http://api.internal/v1/sign-access-token"}
	for _, tc := range []struct {
		name     string
		settings config.Settings
		env      map[string]string
		issues   bool
		reason   string
	}{
		{name: "self-hosted with the managed account", settings: selfHosted, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken, "GF_APP_URL": "https://grafana.example.com"}, issues: true},
		{name: "self-hosted with a URL override", settings: override, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken}, issues: true},
		{name: "self-hosted without the secret", settings: selfHosted, env: map[string]string{"GF_APP_URL": "https://grafana.example.com"}, reason: "the plugin host provides no managed service account token"},
		{name: "self-hosted without a URL", settings: selfHosted, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken}, reason: "the Grafana URL or managed service account token is invalid"},
		{name: "self-hosted with a padded secret", settings: selfHosted, env: map[string]string{"GF_PLUGIN_APP_CLIENT_SECRET": keysManagedToken + "\n", "GF_APP_URL": "https://grafana.example.com"}, reason: "the Grafana URL or managed service account token is invalid"},
		{name: "cloud, configured", settings: cloudConfigured, env: cloudEnv, issues: true},
		{name: "cloud without the setting", settings: cloud, env: cloudEnv, reason: "the Grafana API URL setting is not set"},
		{name: "cloud without the access policy token", settings: cloudConfigured, env: map[string]string{"GF_API_ACCESS_TOKEN_EXCHANGE_URL": "http://api.internal/x"}, reason: "the plugin host provides no access policy token exchange"},
		{name: "cloud without the exchange", settings: cloudConfigured, env: map[string]string{"GF_API_ACCESS_CAP_TOKEN": keysCAPToken}, reason: "the plugin host provides no access policy token exchange"},
		{name: "cloud with an invalid exchange URL", settings: cloudConfigured, env: map[string]string{"GF_API_ACCESS_CAP_TOKEN": keysCAPToken, "GF_API_ACCESS_TOKEN_EXCHANGE_URL": "exchange"}, reason: "the token exchange URL is invalid"},
		{name: "cloud with a missing CA file", settings: cloudConfigured, env: map[string]string{"GF_API_ACCESS_CAP_TOKEN": keysCAPToken, "GF_API_ACCESS_TOKEN_EXCHANGE_URL": "https://api.internal/x", "GF_API_ACCESS_CA_FILE": "/nonexistent/ca.pem"}, reason: "the certificate authority file is invalid"},
		{name: "unknown mode", settings: config.Settings{}, reason: "unknown access mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, reason := newKeyIssuer(tc.settings, env(tc.env))
			assert.Equal(t, tc.issues, client != nil)
			assert.Equal(t, tc.reason, reason)
			for _, private := range []string{keysManagedToken, keysCAPToken} {
				assert.NotContains(t, reason, private)
			}
		})
	}
}
