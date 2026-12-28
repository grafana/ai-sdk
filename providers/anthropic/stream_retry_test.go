package anthropic

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamRetryAfterMessageStartError(t *testing.T) {
	newModel := func(t *testing.T) (provider.LanguageModel, *atomic.Int32) {
		calls := new(atomic.Int32)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			events := transportEvents
			if calls.Add(1) == 1 {
				events = []string{transportEvents[0], `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Retry-After-Ms", "0")
			_, _ = w.Write([]byte(transportSSE(events)))
		}))
		t.Cleanup(server.Close)
		return New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithBaseURL(server.URL), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))), calls
	}

	t.Run("StreamText", func(t *testing.T) {
		model, calls := newModel(t)
		result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))

		assert.Equal(t, "hello", result.Text())
		require.NoError(t, result.Err())
		assert.EqualValues(t, 2, calls.Load())
	})

	t.Run("GenerateText", func(t *testing.T) {
		model, calls := newModel(t)
		result, err := aisdk.GenerateText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))

		require.NoError(t, err)
		assert.Equal(t, "hello", result.Text)
		assert.EqualValues(t, 2, calls.Load())
	})
}
