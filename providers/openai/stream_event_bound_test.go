package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumeStream_MultilineEventOverflow(t *testing.T) {
	const limit = 64
	wire := "data: {\n" + strings.Repeat("data:                \n", 4) + "data: }\n\n" + transportSSE(transportEvents)
	body := &startupBody{ReadCloser: io.NopCloser(strings.NewReader(wire)), closed: make(chan struct{})}
	response := &http.Response{Body: body}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	items := pumpResponseStream(ctx, response, nil, true, limit)
	buffered, err := preflightResponseStream(ctx, items, responses.ResponseNewParams{}, response)
	require.NoError(t, err)
	output := make(chan provider.StreamPart, 4)
	go func() {
		defer close(output)
		consumeStream(ctx, items, buffered, output, nil, buildResult{}, responses.ResponseNewParams{}, response, seqIDGen(), "openai", nil)
	}()
	var parts []provider.StreamPart
	for part := range output {
		parts = append(parts, part)
	}
	require.Len(t, parts, 3)
	assert.Equal(t, provider.PartStreamStart, parts[0].Type)
	assert.Equal(t, provider.PartError, parts[1].Type)
	require.ErrorIs(t, parts[1].APICallError, sse.ErrEventTooLarge)
	assert.False(t, parts[1].APICallError.IsRetryable)
	assert.Equal(t, provider.PartFinish, parts[2].Type)
	assert.Equal(t, &provider.FinishReason{Unified: provider.FinishReasonError, Raw: "error"}, parts[2].FinishReason)
	assert.Equal(t, int32(1), body.closes.Load())
}

func TestDoStream_EventSize(t *testing.T) {
	const miB = 1 << 20
	const completion = `data: {"type":"response.completed","response":{"id":"resp_large","created_at":1741269019,"model":"gpt-5.4","status":"completed","service_tier":"default","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":0}},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`
	for _, tc := range []struct {
		name      string
		prefix    string
		mib       int
		suffix    string
		wantError bool
	}{
		{name: "large first completion", prefix: completion, mib: 65, suffix: `"}]}}` + "\n\n"},
		{name: "oversized unfinished line", prefix: ":", mib: 513, suffix: "\n\n" + transportSSE(transportEvents), wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunk := strings.Repeat("A", miB)
			reads := []io.Reader{strings.NewReader(tc.prefix)}
			for range tc.mib {
				reads = append(reads, strings.NewReader(chunk))
			}
			reads = append(reads, strings.NewReader(tc.suffix))
			wire := &io.LimitedReader{R: io.MultiReader(reads...), N: int64(len(tc.prefix) + tc.mib*miB + len(tc.suffix))}
			body := &startupBody{ReadCloser: io.NopCloser(wire), closed: make(chan struct{})}
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = body
				return response, nil
			})}
			model := NewResponses("test-key", "gpt-5.4", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			result, err := model.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("create an image")}})
			require.NoError(t, err)
			var finish *provider.StreamPart
			var errors []*provider.APICallError
			for part := range result.Stream {
				switch part.Type {
				case provider.PartError:
					errors = append(errors, part.APICallError)
				case provider.PartFinish:
					finish = &part
				case provider.PartTextDelta:
					assert.Fail(t, "read an event after the bound failure")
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
				require.Len(t, errors, 1)
				require.ErrorIs(t, errors[0], sse.ErrEventTooLarge)
				assert.False(t, errors[0].IsRetryable)
				consumed := int64(len(tc.prefix)+tc.mib*miB+len(tc.suffix)) - wire.N
				assert.Greater(t, consumed, int64(512*miB))
				assert.Less(t, consumed, int64(512*miB+miB/2))
				return
			}
			assert.Empty(t, errors)
			require.NotNil(t, finish)
			require.NotNil(t, finish.FinishReason)
			assert.Equal(t, provider.FinishReasonStop, finish.FinishReason.Unified)
			require.NotNil(t, finish.Usage)
			assert.Equal(t, new(10), finish.Usage.InputTokens.Total)
			assert.Equal(t, new(20), finish.Usage.OutputTokens.Total)
		})
	}
}
