package anthropic

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoStream_EventSize(t *testing.T) {
	const miB = 1 << 20
	for _, tc := range []struct {
		name      string
		wantError bool
	}{
		{name: "large first message_start"},
		{name: "oversized multiline ping", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads []io.Reader
			var wantStartSize int
			if tc.wantError {
				reads = append(reads, strings.NewReader(transportSSE(transportEvents[:1])+"event: ping\ndata: {\"type\":\"ping\"}\n"))
				line := "data: " + strings.Repeat(" ", miB) + "\n"
				for range 65 {
					reads = append(reads, strings.NewReader(line))
				}
				reads = append(reads, strings.NewReader("\n"))
			} else {
				prefix := strings.TrimSuffix(transportEvents[0], "}") + `,"padding":"`
				reads = append(reads, strings.NewReader("event: message_start\ndata: "+prefix))
				chunk := strings.Repeat("A", miB)
				for range 33 {
					reads = append(reads, strings.NewReader(chunk))
				}
				reads = append(reads, strings.NewReader("\"}\n\n"))
				wantStartSize = len(prefix) + 33*miB + len(`"}`)
			}
			reads = append(reads, strings.NewReader(transportSSE(transportEvents[1:])))
			body := &startupBody{ReadCloser: io.NopCloser(io.MultiReader(reads...)), closed: make(chan struct{})}
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = body
				return response, nil
			})}
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			result, err := model.DoStream(ctx, provider.CallOptions{
				IncludeRawChunks: true,
				Prompt:           []provider.Message{provider.UserText("hello")},
				ProviderOptions:  provider.BuildProviderOptions(AnthropicOptions{IncludePings: new(true)}),
			})
			require.NoError(t, err)
			var rawSizes []int
			var failures []provider.StreamPart
			var text string
			var finish *provider.StreamPart
			for part := range result.Stream {
				switch part.Type {
				case provider.PartError:
					failures = append(failures, part)
				case provider.PartRaw:
					rawSizes = append(rawSizes, len(part.RawValue))
				case provider.PartPing:
					t.Error("unexpected typed ping")
				case provider.PartTextDelta:
					text += part.Delta
				case provider.PartFinish:
					finish = &part
				}
			}
			require.NoError(t, ctx.Err())
			select {
			case <-body.closed:
			case <-ctx.Done():
				require.FailNow(t, "response body was not closed")
			}
			assert.Equal(t, int32(1), body.closes.Load())
			if tc.wantError {
				require.Len(t, failures, 1)
				failure := failures[0]
				assert.Equal(t, provider.StreamFatalFailure, failure.Disposition)
				require.ErrorIs(t, failure.APICallError, sse.ErrEventTooLarge)
				assert.False(t, failure.APICallError.IsRetryable)
				require.NotNil(t, failure.APICallError.Stream)
				assert.Equal(t, provider.StreamErrorTransport, failure.APICallError.Stream.Origin)
				assert.Len(t, rawSizes, 1)
				assert.Empty(t, text)
				assert.Nil(t, finish)
				return
			}
			assert.Empty(t, failures)
			require.Len(t, rawSizes, len(transportEvents))
			assert.Equal(t, wantStartSize, rawSizes[0])
			assert.Equal(t, "hello", text)
			require.NotNil(t, finish)
			require.NotNil(t, finish.FinishReason)
			assert.Equal(t, provider.FinishReasonStop, finish.FinishReason.Unified)
		})
	}
}
