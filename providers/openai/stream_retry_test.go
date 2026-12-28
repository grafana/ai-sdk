package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamRetryAfterAcceptedGraceError(t *testing.T) {
	newModel := func(t *testing.T) (provider.LanguageModel, *atomic.Int32) {
		calls := new(atomic.Int32)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Retry-After-Ms", "0")
			if calls.Add(1) > 1 {
				_, _ = io.WriteString(w, transportSSE(transportEvents))
				return
			}
			_, _ = io.WriteString(w, transportSSE([]string{`{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","status":"in_progress"}}`}))
			_ = http.NewResponseController(w).Flush()
			time.Sleep(4 * acceptedStreamErrorGrace)
			_, _ = io.WriteString(w, transportSSE([]string{`{"type":"error","sequence_number":2,"code":"server_is_overloaded","message":"Overloaded"}`}))
		}))
		t.Cleanup(server.Close)
		return NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithBaseURL(server.URL), option.WithUnsafeAllowHTTP(), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))), calls
	}

	t.Run("StreamText", func(t *testing.T) {
		model, calls := newModel(t)
		result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))

		assert.NotEmpty(t, result.Text())
		require.NoError(t, result.Err())
		assert.EqualValues(t, 2, calls.Load())
	})

	t.Run("GenerateText", func(t *testing.T) {
		model, calls := newModel(t)
		result, err := aisdk.GenerateText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))

		require.NoError(t, err)
		assert.NotEmpty(t, result.Text)
		assert.EqualValues(t, 2, calls.Load())
	})
}
