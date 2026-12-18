package codingagentkeys

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManagedIssuer_AccountAndTokenOperations(t *testing.T) {
	const prefix = "/grafana%20team/api"
	var profileCalls, roleListCalls atomic.Int32
	mux := http.NewServeMux()
	respond := func(pattern, document string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, document) })
	}
	mux.HandleFunc("GET "+prefix+"/user", func(w http.ResponseWriter, _ *http.Request) {
		profileCalls.Add(1)
		_, _ = io.WriteString(w, `{"orgId":2}`)
	})
	mux.HandleFunc("GET "+prefix+"/serviceaccounts/search", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "coding-agent-alice", r.URL.Query().Get("query"))
		_, _ = io.WriteString(w, `{"totalCount":2,"serviceAccounts":[{"id":8,"name":"coding-agent-alice-else","role":"None"},{"id":9,"name":"coding-agent-alice","role":"None"}]}`)
	})
	respond("GET "+prefix+"/access-control/users/9/roles", fmt.Sprintf(`[{"name":%q},{"name":%q}]`, testInvoker, testAccess))
	mux.HandleFunc("GET "+prefix+"/access-control/roles", func(w http.ResponseWriter, _ *http.Request) {
		roleListCalls.Add(1)
		_, _ = io.WriteString(w, `[]`)
	})
	respond("GET "+prefix+"/serviceaccounts/9/tokens", `[{"id":3,"created":"2026-10-01T12:04:00Z","lastUsedAt":"2026-10-01T12:05:00Z"}]`)
	respond("DELETE "+prefix+"/serviceaccounts/9/tokens/3", `{"message":"deleted"}`)
	mux.HandleFunc("POST "+prefix+"/serviceaccounts/9/tokens", func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		assert.NotEmpty(t, request["name"])
		assert.NotContains(t, request, "secondsToLive")
		_, _ = fmt.Fprintf(w, `{"id":4,"key":%q}`, testSecret)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer synthetic-managed", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	s := New(ManagedIssuer(server.URL+"/grafana%20team", "synthetic-managed", NewHTTPClient()), testGroup, testPlugin, slog.New(slog.DiscardHandler))
	for _, ns := range []string{"default", "stacks-2"} {
		_, err := s.View(t.Context(), ns, "alice")
		require.ErrorIs(t, err, ErrPermissionDenied)
	}
	key, err := s.View(t.Context(), "org-2", "alice")
	require.NoError(t, err)
	require.NotNil(t, key.LastUsedAt)
	assert.Equal(t, 1.0, key.LastUsedAt.Sub(key.CreatedAt).Minutes())
	token, err := s.Create(t.Context(), "org-2", "alice")
	require.NoError(t, err)
	assert.Equal(t, testSecret, token)
	assert.EqualValues(t, 1, profileCalls.Load())
	assert.Zero(t, roleListCalls.Load())
}

func TestGrafanaClient_RolesUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		status      int
		addRole     bool
		unsupported bool
	}{
		{name: "role endpoint absent", status: http.StatusNotFound, body: `{"message":"Not found"}`, unsupported: true},
		{name: "unlicensed Enterprise", status: http.StatusForbidden, body: `{"message":"Unlicensed","traceID":""}`, unsupported: true},
		{name: "permission denied", status: http.StatusForbidden, body: `{"message":"Permission denied"}`},
		{name: "different message casing", status: http.StatusForbidden, body: `{"message":"unlicensed"}`},
		{name: "role add", status: http.StatusForbidden, body: `{"message":"Unlicensed"}`, addRole: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodGet
			if tc.addRole {
				method = http.MethodPost
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, method+" /api/access-control/users/4/roles", r.Method+" "+r.URL.Path)
				if !tc.addRole {
					assert.Equal(t, "true", r.URL.Query().Get("includeHidden"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			root, err := parseURL(server.URL, false)
			require.NoError(t, err)
			api := newGrafanaClient(root, NewHTTPClient(), nil)
			if tc.addRole {
				err = api.AddRole(t.Context(), 4, testInvokerUID)
			} else {
				_, err = api.Roles(t.Context(), 4)
			}
			require.Error(t, err)
			if tc.unsupported {
				require.ErrorIs(t, err, ErrUnsupported)
			} else {
				require.NotErrorIs(t, err, ErrUnsupported)
				assert.True(t, isStatus(err, tc.status))
			}
		})
	}
}

func TestCloudIssuer_UsesTheStackForTheVerifiedNamespace(t *testing.T) {
	var lookups atomic.Int32
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	lookupMux := http.NewServeMux()
	lookupMux.HandleFunc("GET /api/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		assert.Equal(t, "Bearer synthetic-gcom", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get(accessTokenHeader))
		id := r.PathValue("id")
		stackURL := server.URL + "/stack/" + id
		if id == "99" {
			stackURL = "http://stack.example"
		}
		_, _ = fmt.Fprintf(w, `{"url":%q}`, stackURL)
	})
	lookup := httptest.NewServer(lookupMux)
	defer lookup.Close()
	mux.HandleFunc("POST /exchange", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer synthetic-cap", r.Header.Get("Authorization"))
		var request authn.TokenExchangeRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		assert.Equal(t, []string{"grafana"}, request.Audiences)
		assert.Empty(t, request.SubjectToken)
		assert.Nil(t, request.Subject)
		_, _ = fmt.Fprintf(w, `{"data":{"token":%q}}`, "synthetic-"+request.Namespace)
	})
	mux.HandleFunc("GET /stack/{id}/api/serviceaccounts/search", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "synthetic-stacks-"+r.PathValue("id"), r.Header.Get(accessTokenHeader))
		assert.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"serviceAccounts":[]}`)
	})
	client := NewHTTPClient()
	client.Transport = server.Client().Transport
	issuer, err := CloudIssuer(lookup.URL+"/api", "synthetic-gcom", authn.TokenExchangeConfig{TokenExchangeURL: server.URL + "/exchange", Token: "synthetic-cap"}, client)
	require.NoError(t, err)
	for _, ns := range []string{"stacks-31", "stacks-47", "stacks-31"} {
		api, err := issuer(t.Context(), ns)
		require.NoError(t, err)
		_, err = api.FindAccount(t.Context(), "coding-agent-alice")
		require.NoError(t, err)
	}
	_, err = issuer(t.Context(), "default")
	require.ErrorIs(t, err, ErrPermissionDenied)
	assert.EqualValues(t, 2, lookups.Load())

	api, err := issuer(t.Context(), "stacks-99")
	require.ErrorIs(t, err, errGrafanaResponse)
	assert.Nil(t, api)
}

func TestIssuerHTTPClient_Redirect(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		crossOrigin          bool
		wantStatus, wantHits int
	}{
		{name: "same origin", wantStatus: 200, wantHits: 1},
		{name: "cross origin", crossOrigin: true, wantStatus: 302},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			landing := func(_ http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				assert.Equal(t, "synthetic-access", r.Header.Get(accessTokenHeader))
			}
			target := "/landing"
			if tc.crossOrigin {
				other := httptest.NewServer(http.HandlerFunc(landing))
				defer other.Close()
				target = other.URL
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/landing") {
					landing(w, r)
					return
				}
				http.Redirect(w, r, target, http.StatusFound)
			}))
			defer server.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/redirect", nil)
			require.NoError(t, err)
			req.Header.Set(accessTokenHeader, "synthetic-access")
			resp, err := NewHTTPClient().Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, tc.wantStatus, resp.StatusCode)
			assert.EqualValues(t, tc.wantHits, hits.Load())
		})
	}
}
