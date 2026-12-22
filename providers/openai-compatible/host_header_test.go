package openaicompatible

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomHostHeader(t *testing.T) {
	t.Run("WithHeaders sets outbound Host header", func(t *testing.T) {
		var gotHost string
		var gotCustom string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHost = r.Host
			gotCustom = r.Header.Get("X-Custom")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		}))
		defer server.Close()

		m := New("test-model",
			WithBaseURL(server.URL),
			WithHeaders(map[string]string{
				"Host":     "static.example.com",
				"X-Custom": "static-val",
			}),
		)
		_, err := m.DoGenerate(context.Background(), provider.CallOptions{
			Prompt: []provider.Message{provider.NewUserMessage(provider.TextPart("hi"))},
		})
		require.NoError(t, err)
		assert.Equal(t, "static.example.com", gotHost)
		assert.Equal(t, "static-val", gotCustom)
	})

	t.Run("CallOptions.Headers overrides WithHeaders Host case-insensitively", func(t *testing.T) {
		var gotHost string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHost = r.Host
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		}))
		defer server.Close()

		m := New("test-model",
			WithBaseURL(server.URL),
			WithHeaders(map[string]string{"Host": "static.example.com"}),
		)
		_, err := m.DoGenerate(context.Background(), provider.CallOptions{
			Prompt:  []provider.Message{provider.NewUserMessage(provider.TextPart("hi"))},
			Headers: map[string]string{"host": "override.example.com"},
		})
		require.NoError(t, err)
		assert.Equal(t, "override.example.com", gotHost)
	})

	t.Run("DoStream sets outbound Host header", func(t *testing.T) {
		var gotHost string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHost = r.Host
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		}))
		defer server.Close()

		m := New("test-model",
			WithBaseURL(server.URL),
			WithHeaders(map[string]string{"HOST": "stream.example.com"}),
		)
		res, err := m.DoStream(context.Background(), provider.CallOptions{
			Prompt: []provider.Message{provider.NewUserMessage(provider.TextPart("hi"))},
		})
		require.NoError(t, err)
		for range res.Stream {
		}
		assert.Equal(t, "stream.example.com", gotHost)
	})
}
