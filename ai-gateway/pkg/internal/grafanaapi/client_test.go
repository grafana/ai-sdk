package grafanaapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestValidateBaseURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://grafana.example.com":       "https://grafana.example.com",
		"https://grafana.example.com/":      "https://grafana.example.com",
		"https://grafana.example.com/sub//": "https://grafana.example.com/sub",
		"http://127.0.0.1:3000":             "http://127.0.0.1:3000",
	} {
		got, err := grafanaapi.ValidateBaseURL(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{"", "grafana.example.com", "ftp://grafana.example.com", "https://", "https://u:p@grafana.example.com", "https://grafana.example.com?x=1", "https://grafana.example.com#x", "https://grafana.example.com?", "https://grafana.example.com#"} {
		_, err := grafanaapi.ValidateBaseURL(raw)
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

	account, err := client.CreateServiceAccount(ctx, namespace, "coding-agent-pi-u1")
	require.NoError(t, err)
	assert.Equal(t, "coding-agent-pi-u1", account.Name)
	assert.Equal(t, "None", account.Role)

	found, err := client.SearchServiceAccounts(ctx, namespace, "coding-agent-pi-u1")
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, account.ID, found[0].ID)
	none, err := client.SearchServiceAccounts(ctx, namespace, "absent")
	require.NoError(t, err)
	assert.Empty(t, none)

	got, err := client.GetServiceAccount(ctx, namespace, account.ID)
	require.NoError(t, err)
	assert.Equal(t, account, got)

	require.NoError(t, client.SetServiceAccountRoles(ctx, namespace, account.ID, []string{grafanaapi.RoleUID(invokerRole)}))
	roles, err := client.ServiceAccountRoles(ctx, namespace, account.ID)
	require.NoError(t, err)
	assert.Equal(t, []grafanaapi.Role{{UID: grafanaapi.RoleUID(invokerRole), Name: invokerRole}}, roles)
	err = client.SetServiceAccountRoles(ctx, namespace, account.ID, []string{"fixed_unknown"})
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

	require.NoError(t, client.DeleteServiceAccount(ctx, namespace, account.ID))
	_, err = client.GetServiceAccount(ctx, namespace, account.ID)
	require.ErrorIs(t, err, grafanaapi.ErrNotFound)
	assert.False(t, fake.Authenticates(week.Secret), "deleting the account deletes its tokens")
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
					_, _ = w.Write([]byte(`{"orgId":1}`))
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

func TestClient_DoesNotFollowRedirectsOrLeakTheToken(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/user" {
			_, _ = w.Write([]byte(`{"orgId":1}`))
			return
		}
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := newClientAt(t, server.URL)

	_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
	var status *grafanaapi.StatusError
	require.ErrorAs(t, err, &status)
	assert.Equal(t, http.StatusTemporaryRedirect, status.Status)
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
	respond := func(status int, body string) *grafanaapi.Client {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(server.Close)
		client, err := grafanaapi.NewClient(server.URL, nil, stubCredentials{})
		require.NoError(t, err)
		return client
	}
	t.Run("Grafana's message is relayed, bounded", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"`+strings.Repeat("x", 1000)+`"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Equal(t, http.StatusBadRequest, status.Status)
		assert.Len(t, status.Message, 256)
	})
	t.Run("markup is never a message", func(t *testing.T) {
		client := respond(http.StatusBadGateway, "<html>private</html>")
		_, err := client.ListTokens(t.Context(), namespace, 1)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Empty(t, status.Message)
		assert.NotContains(t, err.Error(), "private")
	})
	t.Run("a short plain-text refusal is the message", func(t *testing.T) {
		client := respond(http.StatusBadRequest, "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set\n")
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Equal(t, "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set", status.Message)
	})
	t.Run("markup in a JSON message is never a message", func(t *testing.T) {
		client := respond(http.StatusBadRequest, `{"message":"<img src=x> expiration"}`)
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Empty(t, status.Message)
	})
	t.Run("control characters are never a message", func(t *testing.T) {
		client := respond(http.StatusBadRequest, "bad\x00request")
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Empty(t, status.Message)
	})
	t.Run("an oversized response", func(t *testing.T) {
		client := respond(http.StatusOK, `{"serviceAccounts":[],"x":"`+strings.Repeat("y", 2<<20)+`"}`)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
		require.Error(t, err)
	})
	t.Run("a response that is not JSON", func(t *testing.T) {
		client := respond(http.StatusOK, `not json`)
		_, err := client.GetServiceAccount(t.Context(), namespace, 1)
		require.Error(t, err)
	})
	t.Run("another account than asked for", func(t *testing.T) {
		client := respond(http.StatusOK, `{"id":2,"name":"x"}`)
		_, err := client.GetServiceAccount(t.Context(), namespace, 1)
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
	var path atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		_, _ = w.Write([]byte(`{"totalCount":0,"serviceAccounts":[]}`))
	}))
	defer server.Close()
	client, err := grafanaapi.NewClient(server.URL+"/grafana/", nil, stubCredentials{})
	require.NoError(t, err)
	_, err = client.SearchServiceAccounts(t.Context(), namespace, "x")
	require.NoError(t, err)
	assert.Equal(t, "/grafana/api/serviceaccounts/search", path.Load())
}
