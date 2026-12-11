package openai

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewResponses_CredentialTransport(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(http.Handler) *httptest.Server
		err   string
	}{
		{name: "plaintext loopback", start: httptest.NewServer, err: "authenticated requests require HTTPS"},
		{name: "untrusted TLS", start: httptest.NewTLSServer, err: "certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := tc.start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusBadRequest)
			}))
			t.Cleanup(srv.Close)
			model := NewResponses("dummy-api-key", "gpt-4o", WithRequestOptions(option.WithBaseURL(srv.URL), option.WithMaxRetries(0)))
			params := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}}
			_, err := model.DoGenerate(t.Context(), params)
			require.ErrorContains(t, err, tc.err)
			_, err = model.DoStream(t.Context(), params)
			require.ErrorContains(t, err, tc.err)
			assert.Zero(t, calls.Load())
		})
	}
}
