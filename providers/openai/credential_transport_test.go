package openai

import (
	"context"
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
			opts := WithRequestOptions(option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
			dynamic, err := NewResponsesWithAPIKeyFunc("gpt-4o", func(context.Context) (string, error) {
				return "dummy-api-key", nil
			}, opts)
			require.NoError(t, err)
			for _, auth := range []struct {
				name  string
				model provider.LanguageModel
			}{
				{name: "static", model: NewResponses("dummy-api-key", "gpt-4o", opts)},
				{name: "callback", model: dynamic},
			} {
				t.Run(auth.name, func(t *testing.T) {
					params := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}}
					_, err := auth.model.DoGenerate(t.Context(), params)
					require.ErrorContains(t, err, tc.err)
					_, err = auth.model.DoStream(t.Context(), params)
					require.ErrorContains(t, err, tc.err)
					assert.Zero(t, calls.Load())
				})
			}
		})
	}
}
