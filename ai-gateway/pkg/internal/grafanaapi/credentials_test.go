package grafanaapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

func TestManagedAccount_ServesOnlyItsOrganization(t *testing.T) {
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		assert.Equal(t, "/api/user", r.URL.Path)
		assert.Equal(t, "Bearer "+managedToken, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"orgId":1,"uid":"service-account:managed"}`))
	}))
	defer server.Close()
	credentials, err := grafanaapi.NewManagedAccount(server.URL, managedToken)
	require.NoError(t, err)

	for namespace, served := range map[string]bool{
		"default":        true,
		"stacks-123":     true,
		"org-2":          false,
		"org-1":          false,
		"stacks-0":       false,
		"stacks-x":       false,
		"":               false,
		"*":              false,
		"other":          false,
		"default/../x":   false,
		"stacks-123 ":    false,
		"stacks-123-123": false,
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/serviceaccounts/search", nil)
		err := credentials.Authenticate(t.Context(), namespace, request)
		if served {
			require.NoError(t, err, namespace)
			assert.Equal(t, "Bearer "+managedToken, request.Header.Get("Authorization"))
			continue
		}
		require.ErrorIs(t, err, grafanaapi.ErrNamespace, namespace)
		assert.Empty(t, request.Header.Get("Authorization"), "the token is not sent for "+namespace)
	}
	assert.EqualValues(t, 1, lookups.Load(), "the organization is read once")
}

func TestManagedAccount_RetriesTheOrganizationLookupAfterAFailure(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"orgId":1}`))
	}))
	defer server.Close()
	credentials, err := grafanaapi.NewManagedAccount(server.URL, managedToken)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	err = credentials.Authenticate(t.Context(), "default", request)
	require.Error(t, err)
	require.NotErrorIs(t, err, grafanaapi.ErrNamespace)
	assert.Empty(t, request.Header.Get("Authorization"))
	fail.Store(false)
	require.NoError(t, credentials.Authenticate(t.Context(), "default", request))
}

func TestManagedAccount_ASlowLookupDoesNotBlockOtherRequests(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"orgId":1}`))
	}))
	defer server.Close()
	defer close(release)
	credentials, err := grafanaapi.NewManagedAccount(server.URL, managedToken)
	require.NoError(t, err)

	done := make(chan error, 2)
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		go func() {
			done <- credentials.Authenticate(ctx, "default", httptest.NewRequest(http.MethodGet, "/", nil))
		}()
	}
	for range 2 {
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.DeadlineExceeded)
		case <-time.After(5 * time.Second):
			t.Fatal("a request waited on another's lookup past its own deadline")
		}
	}
	assert.EqualValues(t, 2, started.Load(), "each waiting request runs its own bounded lookup")
}

func TestManagedAccount_RejectsAnOrganizationlessAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"uid":"x"}`)) }))
	defer server.Close()
	credentials, err := grafanaapi.NewManagedAccount(server.URL, managedToken)
	require.NoError(t, err)
	require.Error(t, credentials.Authenticate(t.Context(), "default", httptest.NewRequest(http.MethodGet, "/", nil)))
}

func TestNewManagedAccount_ValidatesItsInputs(t *testing.T) {
	for _, tc := range []struct{ url, token string }{
		{"", managedToken}, {"nope", managedToken},
		{"https://grafana.example.com", ""}, {"https://grafana.example.com", " "}, {"https://grafana.example.com", " private-secret"}, {"https://grafana.example.com", "private-secret\n"},
	} {
		_, err := grafanaapi.NewManagedAccount(tc.url, tc.token)
		require.Error(t, err, tc)
		assert.NotContains(t, err.Error(), "private-secret")
	}
}

var errExchange = errors.New("exchange refused")

type fakeExchanger struct {
	requests []authn.TokenExchangeRequest
	token    string
	err      error
}

func (f *fakeExchanger) Exchange(_ context.Context, request authn.TokenExchangeRequest) (*authn.TokenExchangeResponse, error) {
	f.requests = append(f.requests, request)
	if f.err != nil {
		return nil, f.err
	}
	return &authn.TokenExchangeResponse{Token: f.token}, nil
}

func TestTokenExchange_ServesStackNamespacesOnly(t *testing.T) {
	exchanger := &fakeExchanger{token: "exchanged-token"}
	credentials, err := grafanaapi.NewTokenExchange(exchanger, "grafana")
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	require.NoError(t, credentials.Authenticate(t.Context(), "stacks-123", request))
	assert.Equal(t, "exchanged-token", request.Header.Get(grafanaapi.AccessTokenHeader))
	assert.Empty(t, request.Header.Get("Authorization"))
	assert.Equal(t, []authn.TokenExchangeRequest{{Namespace: "stacks-123", Audiences: []string{"grafana"}}}, exchanger.requests)

	for _, namespace := range []string{"default", "org-2", "stacks-0", "stacks-x", "*", ""} {
		other := httptest.NewRequest(http.MethodGet, "/", nil)
		require.ErrorIs(t, credentials.Authenticate(t.Context(), namespace, other), grafanaapi.ErrNamespace, namespace)
		assert.Empty(t, other.Header.Get(grafanaapi.AccessTokenHeader))
	}
	assert.Len(t, exchanger.requests, 1, "no token is exchanged for a namespace it does not serve")
}

func TestTokenExchange_Failures(t *testing.T) {
	t.Run("exchange refused", func(t *testing.T) {
		credentials, err := grafanaapi.NewTokenExchange(&fakeExchanger{err: errExchange}, "grafana")
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		err = credentials.Authenticate(t.Context(), "stacks-1", request)
		require.ErrorIs(t, err, errExchange)
		require.NotErrorIs(t, err, grafanaapi.ErrNamespace)
		assert.Empty(t, request.Header.Get(grafanaapi.AccessTokenHeader))
	})
	t.Run("no token returned", func(t *testing.T) {
		credentials, err := grafanaapi.NewTokenExchange(&fakeExchanger{}, "grafana")
		require.NoError(t, err)
		require.Error(t, credentials.Authenticate(t.Context(), "stacks-1", httptest.NewRequest(http.MethodGet, "/", nil)))
	})
	t.Run("required inputs", func(t *testing.T) {
		_, err := grafanaapi.NewTokenExchange(nil, "grafana")
		require.Error(t, err)
		_, err = grafanaapi.NewTokenExchange(&fakeExchanger{}, "")
		require.Error(t, err)
	})
}
