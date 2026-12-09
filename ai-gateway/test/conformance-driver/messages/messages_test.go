package messages

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun_LoopbackBoundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		baseURL string
	}{
		{"external", "https://api.anthropic.com"},
		{"query", "http://127.0.0.1:1/?unused=1"},
		{"userinfo", "http://user@127.0.0.1:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(t.Context(), Input{BaseURL: tc.baseURL, Token: "loopback-test"})
			require.ErrorContains(t, err, "requires a loopback URL")
		})
	}
}

func TestRun_ExplicitVersionWithoutRedirect(t *testing.T) {
	const token = "loopback-test"
	for _, tc := range []struct{ name, tools, beta string }{
		{name: "text"},
		{name: "client function", tools: `,"tools":[{"name":"lookup","input_schema":{"type":"object"}}]`, beta: "structured-outputs-2025-11-13"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.URL.Path
				assert.Equal(t, "/prefix/v1/messages", r.URL.Path)
				assert.Equal(t, "2023-06-01", r.Header.Get("Anthropic-Version"))
				assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("X-Api-Key"))
				assert.Equal(t, tc.beta, r.Header.Get("Anthropic-Beta"))
				w.Header().Set("Location", "/unapproved-route")
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			t.Cleanup(server.Close)

			out, err := Run(t.Context(), Input{BaseURL: server.URL + "/prefix", Token: token,
				Request: []byte(`{"model":"fixture","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true` + tc.tools + `}`)})
			require.NoError(t, err)
			observed, ok := out.(capture)
			require.True(t, ok, "unexpected capture type %T", out)
			assert.False(t, observed.Completed)
			require.Len(t, observed.Requests, 1)
			assert.Equal(t, http.StatusTemporaryRedirect, observed.Requests[0].Status)
			assert.Len(t, requests, 1)
		})
	}
}
