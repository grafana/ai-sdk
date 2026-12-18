package openai

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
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
	require.Len(t, parts, 2)
	assert.Equal(t, provider.PartStreamStart, parts[0].Type)
	failure := parts[1]
	assert.Equal(t, provider.PartError, failure.Type)
	assert.Equal(t, provider.StreamFatalFailure, failure.Disposition)
	require.ErrorIs(t, failure.APICallError, sse.ErrEventTooLarge)
	assert.False(t, failure.APICallError.IsRetryable)
	require.NotNil(t, failure.APICallError.Stream)
	assert.Equal(t, provider.StreamErrorTransport, failure.APICallError.Stream.Origin)
	assert.Equal(t, int32(1), body.closes.Load())
}

func TestDoStream_EventSize(t *testing.T) {
	const miB = 1 << 20
	const prefix = `{"type":"response.completed","response":{"id":"resp_large","created_at":1741269019,"model":"gpt-5.4","status":"completed","service_tier":"default","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":0}},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`
	const suffix = `"}]}}`
	const imageMiB = 65
	padding := strings.Repeat("A", miB)
	reads := []io.Reader{strings.NewReader("data: " + prefix)}
	for range imageMiB {
		reads = append(reads, strings.NewReader(padding))
	}
	reads = append(reads, strings.NewReader(suffix+"\n\n"))
	body := &startupBody{ReadCloser: io.NopCloser(io.MultiReader(reads...)), closed: make(chan struct{})}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		response := transportResponse(r, true)
		response.Body = body
		return response, nil
	})}
	model := NewResponses("test-key", "gpt-5.4", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	result, err := model.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("create an image")}, IncludeRawChunks: true})
	require.NoError(t, err)

	var parts []provider.StreamPartType
	for part := range result.Stream {
		parts = append(parts, part.Type)
		switch part.Type {
		case provider.PartError:
			require.FailNow(t, "large completion produced a stream error", "%v", part.APICallError)
		case provider.PartRaw:
			assert.Len(t, part.RawValue, len(prefix)+imageMiB*miB+len(suffix))
			assert.True(t, bytes.HasPrefix(part.RawValue, []byte(prefix)))
			assert.True(t, bytes.HasSuffix(part.RawValue, []byte(suffix)))
		case provider.PartFinish:
			require.NotNil(t, part.FinishReason)
			assert.Equal(t, provider.FinishReasonStop, part.FinishReason.Unified)
			require.NotNil(t, part.Usage)
			assert.Equal(t, new(10), part.Usage.InputTokens.Total)
			assert.Equal(t, new(20), part.Usage.OutputTokens.Total)
		}
	}
	require.NoError(t, ctx.Err())
	assert.Equal(t, []provider.StreamPartType{provider.PartStreamStart, provider.PartRaw, provider.PartFinish}, parts)
	select {
	case <-body.closed:
	case <-ctx.Done():
		require.FailNow(t, "response body was not closed")
	}
	assert.Equal(t, int32(1), body.closes.Load())
}
