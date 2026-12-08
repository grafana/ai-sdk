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

	assert.True(t, fake.Authenticates(week.Secret))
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
		require.ErrorContains(t, err, "Grafana answered 400: "+strings.Repeat("x", 256))
		assert.NotContains(t, err.Error(), strings.Repeat("x", 257))
	})
	t.Run("a status has its sentinel", func(t *testing.T) {
		for status, want := range map[int]error{http.StatusUnauthorized: grafanaapi.ErrUnauthorized, http.StatusForbidden: grafanaapi.ErrForbidden, http.StatusNotFound: grafanaapi.ErrNotFound} {
			client := respond(status, `{"message":"private detail"}`)
			_, err := client.ListTokens(t.Context(), namespace, 1)
			require.ErrorIs(t, err, want, status)
			assert.ErrorContains(t, err, "private detail", "Grafana's own message is kept for the caller")
		}
		client := respond(http.StatusInternalServerError, ``)
		_, err := client.ListTokens(t.Context(), namespace, 1)
		require.EqualError(t, err, "grafanaapi: Grafana answered 500")
	})
	t.Run("markup is never a message", func(t *testing.T) {
		client := respond(http.StatusBadGateway, "<html>private</html>")
		_, err := client.ListTokens(t.Context(), namespace, 1)
		require.EqualError(t, err, "grafanaapi: Grafana answered 502")
	})
	t.Run("a short plain-text refusal of the expiry", func(t *testing.T) {
		const message = "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set"
		client := respond(http.StatusBadRequest, message+"\n")
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.ErrorIs(t, err, grafanaapi.ErrExpiryRefused)
		assert.EqualError(t, err, grafanaapi.ErrExpiryRefused.Error()+": "+message)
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
		client := respond(http.StatusBadRequest, "bad\x00request")
		_, err := client.CreateToken(t.Context(), namespace, 1, "key", 0)
		require.EqualError(t, err, "grafanaapi: Grafana answered 400")
	})
	t.Run("an oversized response", func(t *testing.T) {
		client := respond(http.StatusOK, `{"serviceAccounts":[],"x":"`+strings.Repeat("y", 2<<20)+`"}`)
		_, err := client.SearchServiceAccounts(t.Context(), namespace, "x")
		require.Error(t, err)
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
