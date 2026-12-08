package grafanaapi_test

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi/grafanafake"
)

const (
	managedToken = "managed-token-for-tests"
	namespace    = "default"
)

var invokerRole = grafanafake.KnownRoles[0]

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func newClient(t *testing.T, fake *grafanafake.Grafana) *grafanaapi.Client {
	t.Helper()
	return newClientAt(t, fake.URL())
}

func newClientAt(t *testing.T, url string) *grafanaapi.Client {
	t.Helper()
	credentials, err := grafanaapi.NewManagedAccount(url, managedToken)
	require.NoError(t, err)
	client, err := grafanaapi.NewClient(url, nil, credentials)
	require.NoError(t, err)
	return client
}

func TestValidateURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://grafana.example.com":       "https://grafana.example.com",
		"https://grafana.example.com/":      "https://grafana.example.com",
		"https://grafana.example.com/sub//": "https://grafana.example.com/sub",
		"http://127.0.0.1:3000":             "http://127.0.0.1:3000",
	} {
		got, err := grafanaapi.ValidateURL(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{"", "grafana.example.com", "ftp://grafana.example.com", "https://", "https://u:p@grafana.example.com", "https://grafana.example.com?x=1", "https://grafana.example.com#x", "https://grafana.example.com?", "https://grafana.example.com#"} {
		_, err := grafanaapi.ValidateURL(raw)
		require.Error(t, err, raw)
		assert.NotContains(t, err.Error(), "example.com", "the URL is not echoed")
	}
}

func TestNewClient_RequiresCredentials(t *testing.T) {
	_, err := grafanaapi.NewClient("https://grafana.example.com", nil, nil)
	require.Error(t, err)
	_, err = grafanaapi.NewClient("nope", nil, stubCredentials{})
	require.Error(t, err)
}

type stubCredentials struct{}

func (stubCredentials) Authenticate(_ context.Context, _ string, request *http.Request) error {
	request.Header.Set("Authorization", "Bearer "+managedToken)
	return nil
}

func TestClient_ServiceAccountsTokensAndRoles(t *testing.T) {
	fake := grafanafake.New(t, managedToken, 1)
	client := newClient(t, fake)
	ctx := t.Context()

	account, err := client.CreateServiceAccount(ctx, namespace, "coding-agent-u1")
	require.NoError(t, err)
	assert.Equal(t, "coding-agent-u1", account.Name)
	assert.Equal(t, "None", account.Role)

	found, err := client.SearchServiceAccounts(ctx, namespace, "coding-agent-u1")
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, account.ID, found[0].ID)
	none, err := client.SearchServiceAccounts(ctx, namespace, "absent")
	require.NoError(t, err)
	assert.Empty(t, none)

	assert.Equal(t, account, found[0], "a search result carries what a check of the account needs")

	require.NoError(t, client.AddServiceAccountRole(ctx, namespace, account.ID, grafanaapi.RoleUID(invokerRole)))
	roles, err := client.ServiceAccountRoles(ctx, namespace, account.ID)
	require.NoError(t, err)
	assert.Equal(t, []grafanaapi.Role{{UID: grafanaapi.RoleUID(invokerRole), Name: invokerRole}}, roles)
	require.NoError(t, client.AddServiceAccountRole(ctx, namespace, account.ID, grafanaapi.RoleUID(grafanafake.KnownRoles[1])))
	roles, err = client.ServiceAccountRoles(ctx, namespace, account.ID)
	require.NoError(t, err)
	assert.Len(t, roles, 2, "a role is added to the ones the account holds, not set in their place")
	err = client.AddServiceAccountRole(ctx, namespace, account.ID, "fixed_unknown")
	require.ErrorIs(t, err, grafanaapi.ErrNotFound)

	forever, err := client.CreateToken(ctx, namespace, account.ID, "forever", 0)
	require.NoError(t, err)
	assert.NotEmpty(t, forever.Secret)
	week, err := client.CreateToken(ctx, namespace, account.ID, "week", 7*24*time.Hour)
	require.NoError(t, err)
	tokens, err := client.ListTokens(ctx, namespace, account.ID)
	require.NoError(t, err)
	require.Len(t, tokens, 2)
	byID := map[int64]grafanaapi.Token{}
	for _, token := range tokens {
		byID[token.ID] = token
	}
	assert.Nil(t, byID[forever.ID].Expiration)
	require.NotNil(t, byID[week.ID].Expiration)
	assert.WithinDuration(t, time.Now().Add(7*24*time.Hour), *byID[week.ID].Expiration, time.Minute)
	assert.False(t, byID[week.ID].Revoked)
	assert.False(t, byID[week.ID].Expired)

	require.NoError(t, client.DeleteToken(ctx, namespace, account.ID, forever.ID))
	assert.False(t, fake.Authenticates(forever.Secret))
	require.ErrorIs(t, client.DeleteToken(ctx, namespace, account.ID, forever.ID), grafanaapi.ErrNotFound)
}

func TestClient_RoleAssignmentAvailable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   bool
		err    bool
	}{
		{name: "Enterprise or Cloud", status: http.StatusOK, want: true},
		{name: "the Gateway's account lacks the status permission", status: http.StatusForbidden, want: true},
		{name: "Grafana OSS", status: http.StatusNotFound},
		{name: "unauthorized", status: http.StatusUnauthorized, err: true},
		{name: "server error", status: http.StatusInternalServerError, err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/user" {
					writeJSON(w, `{"orgId":1}`)
					return
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			available, err := newClientAt(t, server.URL).RoleAssignmentAvailable(t.Context(), namespace)
			assert.Equal(t, tc.want, available)
			assert.Equal(t, tc.err, err != nil, "%v", err)
		})
	}
}

func TestClient_RoleAssignmentAvailableIgnoresTheBody(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
		want        bool
		err         bool
	}{
		{name: "an object", status: http.StatusOK, contentType: "application/json", body: `{"enabled":true}`, want: true},
		{name: "a number", status: http.StatusOK, contentType: "application/json", body: `1`, want: true},
		{name: "text", status: http.StatusOK, contentType: "text/plain", body: `ok`, want: true},
		{name: "no content", status: http.StatusNoContent, want: true},
		{name: "Grafana OSS, which answers a JSON 404", status: http.StatusNotFound, contentType: "application/json", body: `{"message":"Not found"}`},
		{name: "a plain-text 404 from a proxy", status: http.StatusNotFound, contentType: "text/plain", body: "404 page not found\n"},
		{name: "an HTML 404 from a proxy", status: http.StatusNotFound, contentType: "text/html", body: "<html>not found</html>"},
		{name: "a plain-text 403 from a proxy", status: http.StatusForbidden, contentType: "text/plain", body: "RBAC: access denied", want: true},
		{name: "an HTML 502", status: http.StatusBadGateway, contentType: "text/html", body: "<html>bad gateway</html>", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/user" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"orgId":1}`))
					return
				}
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			available, err := newClientAt(t, server.URL).RoleAssignmentAvailable(t.Context(), namespace)
			assert.Equal(t, tc.want, available)
			assert.Equal(t, tc.err, err != nil, "%v", err)
		})
	}
}

func TestClient_ReadsWhatTheChecksNeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/serviceaccounts/search"):
			writeJSON(w, `{"totalCount":1,"serviceAccounts":[{"id":7,"uid":"u","name":"n","login":"sa-1-n","orgId":2,"role":"Editor","isDisabled":true,"isExternal":true,"tokens":1}]}`)
		case strings.HasSuffix(r.URL.Path, "/tokens"):
			_, _ = w.Write([]byte(`[
				{"id":1,"name":"used","created":"2026-01-01T00:00:00Z","lastUsedAt":"2026-01-02T03:04:05Z","expiration":"2026-02-01T00:00:00Z","hasExpired":true,"isRevoked":true},
				{"id":2,"name":"unused","created":"2026-01-01T00:00:00Z","lastUsedAt":null,"expiration":null,"hasExpired":false,"isRevoked":null}
			]`))
		case strings.HasSuffix(r.URL.Path, "/roles"):
			writeJSON(w, `[{"uid":"fixed_abc","name":"fixed:aigateway:modelinvoker","version":1,"created":"2026-01-01T00:00:00Z","updated":"2026-01-01T00:00:00Z"}]`)
		}
	}))
	defer server.Close()
	client, err := grafanaapi.NewClient(server.URL, nil, stubCredentials{})
	require.NoError(t, err)

	accounts, err := client.SearchServiceAccounts(t.Context(), namespace, "n")
	require.NoError(t, err)
	assert.Equal(t, []grafanaapi.Account{{ID: 7, Name: "n", OrgID: 2, Role: "Editor", Disabled: true, External: true}}, accounts)

	tokens, err := client.ListTokens(t.Context(), namespace, 7)
	require.NoError(t, err)
	require.Len(t, tokens, 2)
	assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), tokens[0].LastUsedAt.UTC())
	assert.Equal(t, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), tokens[0].Expiration.UTC())
	assert.True(t, tokens[0].Expired)
	assert.True(t, tokens[0].Revoked)
	assert.Nil(t, tokens[1].LastUsedAt, "null is no time")
	assert.Nil(t, tokens[1].Expiration)
	assert.False(t, tokens[1].Expired)
	assert.False(t, tokens[1].Revoked)

	roles, err := client.ServiceAccountRoles(t.Context(), namespace, 7)
	require.NoError(t, err)
	assert.Equal(t, []grafanaapi.Role{{UID: "fixed_abc", Name: "fixed:aigateway:modelinvoker"}}, roles)
}

func TestClient_NeverLogsATokenWhateverTheEnvironment(t *testing.T) {
	t.Setenv("DEBUG", "1")
	t.Setenv("SWAGGER_DEBUG", "1")
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	require.NoError(t, err)
	original := os.Stderr
	os.Stderr = stderr
	t.Cleanup(func() { os.Stderr = original })

	fake := grafanafake.New(t, managedToken, 1)
	client := newClient(t, fake)
	account, err := client.CreateServiceAccount(t.Context(), namespace, "coding-agent-u1")
	require.NoError(t, err)
	created, err := client.CreateToken(t.Context(), namespace, account.ID, "key", 0)
	require.NoError(t, err)
	require.NotEmpty(t, created.Secret)

	logged, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	assert.NotContains(t, string(logged), created.Secret)
	assert.Empty(t, string(logged), "the runtime's debug output stays off")
}

type recordingCredentials struct {
	namespaces []string
}

func (r *recordingCredentials) Authenticate(_ context.Context, namespace string, request *http.Request) error {
	r.namespaces = append(r.namespaces, namespace)
	request.Header.Set("Authorization", "Bearer "+managedToken)
	return nil
}

func TestClient_AuthenticatesEachCallForItsNamespace(t *testing.T) {
	fake := grafanafake.New(t, managedToken, 1)
	credentials := &recordingCredentials{}
	client, err := grafanaapi.NewClient(fake.URL(), nil, credentials)
	require.NoError(t, err)
	ctx := t.Context()

	account, err := client.CreateServiceAccount(ctx, "org-1", "coding-agent-u1")
	require.NoError(t, err)
	_, err = client.SearchServiceAccounts(ctx, "org-2", "x")
	require.NoError(t, err)
	_, err = client.ServiceAccountRoles(ctx, "stacks-3", account.ID)
	require.NoError(t, err)
	require.NoError(t, client.AddServiceAccountRole(ctx, "org-4", account.ID, grafanaapi.RoleUID(invokerRole)))
	_, err = client.ListTokens(ctx, "stacks-5", account.ID)
	require.NoError(t, err)
	token, err := client.CreateToken(ctx, "org-6", account.ID, "key", 0)
	require.NoError(t, err)
	require.NoError(t, client.DeleteToken(ctx, "stacks-7", account.ID, token.ID))
	_, err = client.RoleAssignmentAvailable(ctx, "org-8")
	require.NoError(t, err)
	assert.Equal(t, []string{"org-1", "org-2", "stacks-3", "org-4", "stacks-5", "org-6", "stacks-7", "org-8"}, credentials.namespaces)
}

func TestClient_AnotherOrganizationsNamespaceReachesNothing(t *testing.T) {
	fake := grafanafake.New(t, managedToken, 1)
	client := newClient(t, fake)
	_, err := client.CreateServiceAccount(t.Context(), "org-2", "coding-agent-u1")
	require.ErrorIs(t, err, grafanaapi.ErrNamespace)
	_, err = client.SearchServiceAccounts(t.Context(), "org-3", "x")
	require.ErrorIs(t, err, grafanaapi.ErrNamespace)
	_, err = client.ListTokens(t.Context(), "", 1)
	require.ErrorIs(t, err, grafanaapi.ErrNamespace, "a call without a namespace is refused")
	assert.NotContains(t, strings.Join(fake.Calls(), " "), "/api/serviceaccounts", "no request for the other namespaces leaves the Gateway")
}

func TestClient_DoesNotFollowRedirectsOrLeakTheToken(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/user" {
			writeJSON(w, `{"orgId":1}`)
			return
		}
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := newClientAt(t, server.URL)

	_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
	require.ErrorContains(t, err, "Grafana answered 307")
	assert.Zero(t, leaked.Load(), "the redirect target receives nothing")

	lookup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer lookup.Close()
	redirected, err := grafanaapi.NewManagedAccount(lookup.URL, managedToken)
	require.NoError(t, err)
	require.Error(t, redirected.Authenticate(t.Context(), namespace, httptest.NewRequest(http.MethodGet, "/", nil)))
	assert.Zero(t, leaked.Load(), "the organization lookup does not follow redirects either")
}

func TestClient_BoundsAndDescribesFailures(t *testing.T) {
	answer := func(contentType string, status int, body string) *grafanaapi.Client {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(server.Close)
		client, err := grafanaapi.NewClient(server.URL, nil, stubCredentials{})
		require.NoError(t, err)
		return client
	}
	respond := func(status int, body string) *grafanaapi.Client { return answer("application/json", status, body) }
	t.Run("Grafana's message is relayed, bounded", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"`+strings.Repeat("x", 1000)+`"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.ErrorContains(t, err, "Grafana answered 400: "+strings.Repeat("x", 256))
		assert.NotContains(t, err.Error(), strings.Repeat("x", 257))
	})
	t.Run("a status has its sentinel", func(t *testing.T) {
		for status, want := range map[int]error{http.StatusUnauthorized: grafanaapi.ErrUnauthorized, http.StatusForbidden: grafanaapi.ErrForbidden, http.StatusNotFound: grafanaapi.ErrNotFound} {
			client := respond(status, `{"message":"private detail"}`)
			_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
			require.ErrorIs(t, err, want, status)
			assert.ErrorContains(t, err, "private detail", "Grafana's own message is kept for the caller")
			_, err = client.ListTokens(t.Context(), namespace, 1)
			require.ErrorIs(t, err, want, "a status the operation does not list has its sentinel too")
		}
		client := respond(http.StatusInternalServerError, ``)
		_, err := client.ListTokens(t.Context(), namespace, 1)
		require.EqualError(t, err, "grafanaapi: Grafana answered 500")
	})
	t.Run("an answer that is not a JSON document has no status of its own", func(t *testing.T) {
		for _, tc := range []struct {
			name, contentType, body string
			status                  int
		}{
			{"a proxy's HTML page", "text/html", "<html>private</html>", http.StatusNotFound},
			{"plain text", "text/plain", "RBAC: access denied", http.StatusForbidden},
			{"text that Grafana words as a refusal of the expiry", "text/plain; charset=utf-8", "The expiration date input exceeds the limit for service account access tokens expiration date", http.StatusBadRequest},
			{"JSON without its type", "text/plain", `{"message":"private detail"}`, http.StatusUnauthorized},
		} {
			_, err := answer(tc.contentType, tc.status, tc.body).CreateToken(t.Context(), namespace, 1, "key", 0)
			require.Error(t, err, tc.name)
			for _, sentinel := range []error{grafanaapi.ErrNotFound, grafanaapi.ErrForbidden, grafanaapi.ErrUnauthorized, grafanaapi.ErrExpiryRefused, grafanaapi.ErrAlreadyExists} {
				assert.NotErrorIs(t, err, sentinel, tc.name)
			}
			assert.NotContains(t, err.Error(), "private", tc.name)
		}
	})
	t.Run("a refusal over the bound is a failure of the bound", func(t *testing.T) {
		client := respond(http.StatusForbidden, `{"message":"`+strings.Repeat("x", 2<<20)+`"}`)
		_, err := client.ListTokens(t.Context(), namespace, 1)
		var tooLarge *http.MaxBytesError
		require.ErrorAs(t, err, &tooLarge)
		assert.Less(t, len(err.Error()), 1024)
	})
	t.Run("a response of exactly the bound is read", func(t *testing.T) {
		const bound = 1 << 20
		padding := strings.Repeat(" ", bound-len(`{"totalCount":0,"serviceAccounts":[]}`))
		client := respond(http.StatusOK, `{"totalCount":0,"serviceAccounts":[]}`+padding)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
		require.NoError(t, err)
	})
	t.Run("a JSON refusal of the expiry", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"Number of seconds before expiration should be set"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.ErrorIs(t, err, grafanaapi.ErrExpiryRefused)
	})
	t.Run("only a token request can be an expiry refusal", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"expiration"}`)
		_, err := client.CreateServiceAccount(t.Context(), namespace, "x")
		require.NotErrorIs(t, err, grafanaapi.ErrExpiryRefused)
		for _, body := range []string{`{"message":"Bad request data"}`, `{"message":"expiration"}`} {
			status := http.StatusInternalServerError
			_, err := respond(status, body).CreateToken(t.Context(), namespace, 1, "key", 0)
			require.NotErrorIs(t, err, grafanaapi.ErrExpiryRefused, "a refusal that is not a 400")
		}
		_, err = respond(http.StatusBadRequest, `{"message":"Bad request data"}`).CreateToken(t.Context(), namespace, 1, "key", 0)
		require.NotErrorIs(t, err, grafanaapi.ErrExpiryRefused, "a 400 that names no expiration")
	})
	t.Run("a refused account name", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			status  int
			body    string
			refused bool
		}{
			{"a bad request that says it exists", http.StatusBadRequest, `{"message":"service account already exists"}`, true},
			{"a conflict", http.StatusConflict, ``, true},
			{"another bad request", http.StatusBadRequest, `{"message":"Bad request data"}`, false},
			{"a server error that says it", http.StatusInternalServerError, `{"message":"already exists"}`, false},
		} {
			_, err := respond(tc.status, tc.body).CreateServiceAccount(t.Context(), namespace, "x")
			require.Equal(t, tc.refused, errors.Is(err, grafanaapi.ErrAlreadyExists), tc.name)
		}
	})
	t.Run("markup in a JSON message is never a message", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"<img src=x> expiration"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.EqualError(t, err, "grafanaapi: Grafana answered 400")
	})
	t.Run("control characters are never a message", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"bad\u0000request expiration"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.EqualError(t, err, "grafanaapi: Grafana answered 400")
	})
	t.Run("an oversized response", func(t *testing.T) {
		client := respond(http.StatusOK, `{"serviceAccounts":[],"x":"`+strings.Repeat("y", 2<<20)+`"}`)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
		var tooLarge *http.MaxBytesError
		require.ErrorAs(t, err, &tooLarge)
	})
	t.Run("a response that is not JSON", func(t *testing.T) {
		client := respond(http.StatusOK, `not json`)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
		require.Error(t, err)
	})
	t.Run("a search with more matches than a page", func(t *testing.T) {
		client := respond(http.StatusOK, `{"totalCount":1001,"serviceAccounts":[{"id":1,"name":"a"}]}`)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "a")
		require.Error(t, err)
	})
	t.Run("a created token without a secret", func(t *testing.T) {
		client := respond(http.StatusOK, `{"id":1,"name":"k","key":""}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "k", 0)
		require.Error(t, err)
	})
	t.Run("a created account without an ID", func(t *testing.T) {
		client := respond(http.StatusCreated, `{"name":"k"}`)
		_, err := client.CreateServiceAccount(t.Context(), namespace, "k")
		require.Error(t, err)
	})
	t.Run("a transport failure names no query or credential", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		client, err := grafanaapi.NewClient(server.URL, nil, stubCredentials{})
		require.NoError(t, err)
		server.Close()
		_, err = client.SearchServiceAccounts(t.Context(), namespace, "private-query")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "private-query")
		assert.NotContains(t, err.Error(), managedToken)
	})
	t.Run("credentials refuse the namespace", func(t *testing.T) {
		client, err := grafanaapi.NewClient("https://grafana.example.com", nil, refusingCredentials{})
		require.NoError(t, err)
		_, err = client.SearchServiceAccounts(t.Context(), "org-2", "x")
		require.ErrorIs(t, err, grafanaapi.ErrNamespace)
	})
}

type refusingCredentials struct{}

func (refusingCredentials) Authenticate(context.Context, string, *http.Request) error {
	return grafanaapi.ErrNamespace
}

func TestClient_BaseURLPathPrefixesEveryRequest(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		want   string
	}{
		{prefix: "/grafana/", want: "/grafana/api/serviceaccounts/search"},
		{prefix: "/sub/path", want: "/sub/path/api/serviceaccounts/search"},
		{prefix: "/with%20space", want: "/with space/api/serviceaccounts/search"},
		{prefix: "/100%25", want: "/100%/api/serviceaccounts/search"},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			var path atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.Path)
				writeJSON(w, `{"totalCount":0,"serviceAccounts":[]}`)
			}))
			defer server.Close()
			client, err := grafanaapi.NewClient(server.URL+tc.prefix, nil, stubCredentials{})
			require.NoError(t, err)
			_, err = client.SearchServiceAccounts(t.Context(), namespace, "x")
			require.NoError(t, err)
			assert.Equal(t, tc.want, path.Load())
		})
	}
}

func TestManagedAccount_LooksUpItsOrganizationUnderAPathPrefix(t *testing.T) {
	var path atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		writeJSON(w, `{"orgId":1}`)
	}))
	defer server.Close()
	credentials, err := grafanaapi.NewManagedAccount(server.URL+"/grafana/", managedToken)
	require.NoError(t, err)
	require.NoError(t, credentials.Authenticate(t.Context(), namespace, httptest.NewRequest(http.MethodGet, "/", nil)))
	assert.Equal(t, "/grafana/api/user", path.Load())
}

func TestNewHTTPClient(t *testing.T) {
	t.Run("never follows a redirect and has a timeout", func(t *testing.T) {
		var leaked atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
		defer target.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		client, err := grafanaapi.NewHTTPClient("")
		require.NoError(t, err)
		assert.Equal(t, grafanaapi.RequestTimeout, client.Timeout)
		response, err := client.Get(server.URL)
		require.NoError(t, err)
		_ = response.Body.Close()
		assert.Equal(t, http.StatusTemporaryRedirect, response.StatusCode)
		assert.Zero(t, leaked.Load())
	})
	t.Run("trusts the certificate authority file", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer server.Close()
		caFile := filepath.Join(t.TempDir(), "ca.pem")
		require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600))

		trusting, err := grafanaapi.NewHTTPClient(caFile)
		require.NoError(t, err)
		response, err := trusting.Get(server.URL)
		require.NoError(t, err)
		_ = response.Body.Close()

		system, err := grafanaapi.NewHTTPClient("")
		require.NoError(t, err)
		_, err = system.Get(server.URL)
		require.Error(t, err, "without the file the certificate is not trusted")
	})
	t.Run("refuses a missing file", func(t *testing.T) {
		_, err := grafanaapi.NewHTTPClient(filepath.Join(t.TempDir(), "missing.pem"))
		require.Error(t, err)
	})
}
