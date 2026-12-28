package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These cases port the "pre-output stream retries" tests of the registered
// upstream stream-text.test.ts.

func retryableErrorPart() provider.StreamPart {
	return provider.StreamPart{Type: provider.PartError, APICallError: retryableAPIError("overloaded", nil)}
}

func recoveredParts() []provider.StreamPart {
	return []provider.StreamPart{
		{Type: provider.PartStreamStart},
		{Type: provider.PartResponseMeta, ResponseID: "recovered-id"},
		{Type: provider.PartTextStart, ID: "1"},
		{Type: provider.PartTextDelta, ID: "1", Delta: "recovered"},
		{Type: provider.PartTextEnd, ID: "1"},
		{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	}
}

// attemptModel serves parts(n) on the n-th call, counting from 1.
func attemptModel(calls *atomic.Int32, parts func(call int32) ([]provider.StreamPart, error)) *mockModel {
	return &mockModel{
		streamFunc: func(_ context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			attempt, err := parts(calls.Add(1))
			if err != nil {
				return nil, err
			}
			ch := make(chan provider.StreamPart, len(attempt))
			for _, part := range attempt {
				ch <- part
			}
			close(ch)
			return &provider.StreamResult{Stream: ch}, nil
		},
	}
}

func failOnce(failed ...provider.StreamPart) func(int32) ([]provider.StreamPart, error) {
	return func(call int32) ([]provider.StreamPart, error) {
		if call == 1 {
			return failed, nil
		}
		return recoveredParts(), nil
	}
}

func alwaysFail(int32) ([]provider.StreamPart, error) {
	return []provider.StreamPart{{Type: provider.PartStreamStart}, retryableErrorPart()}, nil
}

func streamRetryTestOptions(extra ...StreamOption) []StreamOption {
	return append([]StreamOption{WithModelMessages(provider.UserText("hi")), fastRetryTiming}, extra...)
}

func TestStreamText_PreOutputStreamRetryRecovers(t *testing.T) {
	tests := map[string][]provider.StreamPart{
		"error only":        {retryableErrorPart()},
		"stream start":      {{Type: provider.PartStreamStart}, retryableErrorPart()},
		"response metadata": {{Type: provider.PartResponseMeta, ResponseID: "failed-id"}, retryableErrorPart()},
		"fatal disposition": {{Type: provider.PartError, Disposition: provider.StreamFatalFailure, APICallError: retryableAPIError("reset", nil)}},
		"native failed finish": {retryableErrorPart(), {
			Type: provider.PartFinish, Disposition: provider.StreamNativeFailedFinish,
			FinishReason: &provider.FinishReason{Unified: provider.FinishReasonError},
		}},
	}
	for name, failed := range tests {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var chunkErrors, callbackErrors, stepStarts int
			result := StreamText(context.Background(), attemptModel(&calls, failOnce(failed...)), streamRetryTestOptions(
				OnError(func(error) { callbackErrors++ }),
				OnStepStart(func(OnStepStartState) { stepStarts++ }),
				OnChunk(func(s OnChunkState) {
					if _, ok := s.Chunk.(StreamError); ok {
						chunkErrors++
					}
				}),
			)...)

			var chunks []ChunkType
			for chunk := range result.ToUIMessageStream() {
				chunks = append(chunks, chunk.Type)
			}

			assert.Equal(t, []ChunkType{
				ChunkStart, ChunkStartStep, ChunkTextStart, ChunkTextDelta, ChunkTextEnd, ChunkFinishStep, ChunkFinish,
			}, chunks)
			assert.Equal(t, int32(2), calls.Load())
			assert.NoError(t, result.Err())
			assert.Equal(t, "recovered", result.Text())
			assert.Equal(t, "recovered-id", result.Response().ID)
			assert.Len(t, result.Steps(), 1)
			assert.Equal(t, 1, stepStarts)
			assert.Zero(t, callbackErrors)
			assert.Zero(t, chunkErrors)
		})
	}
}

func TestStreamText_PreOutputStreamRetryKeepsRawParts(t *testing.T) {
	var calls atomic.Int32
	model := attemptModel(&calls, func(call int32) ([]provider.StreamPart, error) {
		raw := provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{}`)}
		if call == 1 {
			return []provider.StreamPart{raw, retryableErrorPart()}, nil
		}
		return append([]provider.StreamPart{raw}, recoveredParts()...), nil
	})

	result := StreamText(context.Background(), model, streamRetryTestOptions()...)
	var raws, stepStarts int
	for part := range result.FullStream() {
		switch part.(type) {
		case StreamRaw:
			raws++
		case StreamStartStep:
			stepStarts++
		}
	}

	assert.Equal(t, 2, raws)
	assert.Equal(t, 1, stepStarts)
	assert.Equal(t, "recovered", result.Text())
}

func TestStreamText_NoStreamRetryAfterOutput(t *testing.T) {
	tests := map[string]provider.StreamPart{
		"text start":       {Type: provider.PartTextStart, ID: "p"},
		"text delta":       {Type: provider.PartTextDelta, ID: "p", Delta: "partial"},
		"reasoning delta":  {Type: provider.PartReasoningDelta, ID: "r", Delta: "x"},
		"tool input start": {Type: provider.PartToolInputStart, ID: "c", ToolName: "tool"},
		"tool call":        {Type: provider.PartToolCall, ToolCallID: "c", ToolName: "tool", Input: `{}`},
		"source":           {Type: provider.PartSource, Source: &provider.SourceInfo{ID: "s", URL: "https://example.com"}},
		"file":             {Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeData, Bytes: []byte{1}}},
		"custom":           {Type: provider.PartCustom, Kind: "test.kind"},
	}
	for name, output := range tests {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var callbackErrors int
			result := StreamText(context.Background(), attemptModel(&calls, failOnce(output, retryableErrorPart())),
				streamRetryTestOptions(OnError(func(error) { callbackErrors++ }))...)
			result.Wait()

			assert.Equal(t, int32(1), calls.Load())
			assert.Equal(t, 1, callbackErrors)
			assert.Error(t, result.Err())
		})
	}
}

func TestStreamText_NoStreamRetry(t *testing.T) {
	notRetryable := provider.StreamPart{Type: provider.PartError, APICallError: nonRetryableAPIError("bad request")}
	tests := map[string]struct {
		failed  provider.StreamPart
		options []StreamOption
	}{
		"non-retryable error":   {failed: notRetryable},
		"error without details": {failed: provider.StreamPart{Type: provider.PartError}},
		"retries disabled":      {failed: retryableErrorPart(), options: []StreamOption{WithMaxRetries(0)}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			result := StreamText(context.Background(), attemptModel(&calls, failOnce(tc.failed)), streamRetryTestOptions(tc.options...)...)
			result.Wait()

			assert.Equal(t, int32(1), calls.Load())
			assert.Error(t, result.Err())
		})
	}
}

func TestStreamText_NoStreamRetryForToolChoiceViolation(t *testing.T) {
	var calls atomic.Int32
	result := StreamText(context.Background(), attemptModel(&calls, func(int32) ([]provider.StreamPart, error) {
		return []provider.StreamPart{{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}}, nil
	}), streamRetryTestOptions(WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceRequired}))...)
	result.Wait()

	assert.Equal(t, int32(1), calls.Load())
	assert.Error(t, result.Err())
}

func TestStreamText_PreOutputStreamRetryBudget(t *testing.T) {
	requestError := retryableAPIError("request failed", nil)
	tests := map[string]struct {
		parts      func(int32) ([]provider.StreamPart, error)
		options    []StreamOption
		wantCalls  int32
		wantRetry  bool
		wantErrMsg string
	}{
		"default budget": {parts: alwaysFail, wantCalls: 3, wantErrMsg: "overloaded"},
		"explicit budget": {
			parts: alwaysFail, options: []StreamOption{WithMaxRetries(1)}, wantCalls: 2, wantErrMsg: "overloaded",
		},
		"request retries keep their RetryError": {
			parts:     func(int32) ([]provider.StreamPart, error) { return nil, requestError },
			wantCalls: 3, wantRetry: true, wantErrMsg: "request failed",
		},
		"request failure after stream retries is unwrapped": {
			parts: func(call int32) ([]provider.StreamPart, error) {
				if call <= 2 {
					return alwaysFail(call)
				}
				return nil, requestError
			},
			wantCalls: 3, wantErrMsg: "request failed",
		},
		"request and stream retries share the budget": {
			parts: func(call int32) ([]provider.StreamPart, error) {
				if call == 1 {
					return nil, requestError
				}
				return alwaysFail(call)
			},
			options: []StreamOption{WithMaxRetries(1)}, wantCalls: 2, wantErrMsg: "overloaded",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var callbackErrors []error
			options := append(tc.options, OnError(func(err error) { callbackErrors = append(callbackErrors, err) }))
			result := StreamText(context.Background(), attemptModel(&calls, tc.parts), streamRetryTestOptions(options...)...)
			result.Wait()

			assert.Equal(t, tc.wantCalls, calls.Load())
			require.Len(t, callbackErrors, 1)
			assert.ErrorContains(t, result.Err(), tc.wantErrMsg)
			var retryErr *RetryError
			assert.Equal(t, tc.wantRetry, errors.As(result.Err(), &retryErr))
		})
	}
}

func TestStreamText_PreOutputStreamRetryUsesFailingAttemptHeaders(t *testing.T) {
	tests := map[string]struct {
		errorHeaders    map[string][]string
		responseHeaders map[string]string
	}{
		"error headers":    {errorHeaders: map[string][]string{"Retry-After-Ms": {"300"}}},
		"response headers": {responseHeaders: map[string]string{"retry-after-ms": "300"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			model := &mockModel{
				streamFunc: func(_ context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
					if calls.Add(1) > 1 {
						return &provider.StreamResult{Stream: textStreamParts("recovered")}, nil
					}
					ch := make(chan provider.StreamPart, 1)
					ch <- provider.StreamPart{Type: provider.PartError, APICallError: retryableAPIError("overloaded", tc.errorHeaders)}
					close(ch)
					return &provider.StreamResult{Stream: ch, Response: &provider.ResponseHeaders{Headers: tc.responseHeaders}}, nil
				},
			}

			start := time.Now()
			result := StreamText(context.Background(), model, streamRetryTestOptions()...)

			assert.Equal(t, "recovered", result.Text())
			assert.GreaterOrEqual(t, time.Since(start), 300*time.Millisecond)
		})
	}
}

func TestStreamText_AbortDuringStreamRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	discarded := make(chan struct{})
	model := &mockModel{
		streamFunc: func(attemptCtx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			calls.Add(1)
			ch := make(chan provider.StreamPart, 1)
			ch <- retryableErrorPart()
			go func() {
				<-attemptCtx.Done()
				close(ch)
				close(discarded)
				cancel()
			}()
			return &provider.StreamResult{Stream: ch}, nil
		},
	}

	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), withRetryTiming(30_000, 1))

	assert.Equal(t, []TextStreamPart{StreamStart{}, StreamAbort{Reason: context.Canceled.Error()}}, collectLifecycleParts(result))
	assert.Equal(t, int32(1), calls.Load())
	<-discarded
}

func TestStreamText_PreOutputStreamRetryStartsStepFromKeptAttempt(t *testing.T) {
	var calls atomic.Int32
	model := attemptModel(&calls, func(call int32) ([]provider.StreamPart, error) {
		start := provider.StreamPart{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: "other", Message: fmt.Sprintf("attempt %d", call)}}}
		if call == 1 {
			return []provider.StreamPart{start, {Type: provider.PartResponseMeta, ResponseID: "failed-id"}, retryableErrorPart()}, nil
		}
		return append([]provider.StreamPart{start}, recoveredParts()[1:]...), nil
	})

	result := StreamText(context.Background(), model, streamRetryTestOptions()...)
	var warnings []string
	for part := range result.FullStream() {
		if start, ok := part.(StreamStartStep); ok {
			for _, warning := range start.Warnings {
				warnings = append(warnings, warning.Message)
			}
		}
	}

	require.NoError(t, result.Err())
	assert.Equal(t, []string{"attempt 2"}, warnings)
}

func TestStreamText_CancellationKeepsHeldMessageMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan provider.StreamPart)
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: ch}, nil
	}}

	result := StreamText(ctx, model, streamRetryTestOptions()...)
	ch <- provider.StreamPart{Type: provider.PartCustom, Kind: anthropicMessageStartKind}
	// The next part is received only after the held one has been processed.
	ch <- provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{}`)}
	cancel()

	var stepStarts, customs int
	for part := range result.FullStream() {
		switch part.(type) {
		case StreamStartStep:
			stepStarts++
		case StreamCustom:
			customs++
		}
	}

	assert.Equal(t, 1, stepStarts)
	assert.Equal(t, 1, customs)
}

func TestStreamText_HeldMetadataOnlyStepKeepsRequestBody(t *testing.T) {
	body := json.RawMessage(`{"prompt":"test"}`)
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		ch := make(chan provider.StreamPart, 1)
		ch <- provider.StreamPart{Type: provider.PartCustom, Kind: anthropicMessageStartKind}
		close(ch)
		return &provider.StreamResult{Stream: ch, Request: &provider.RequestMetadata{Body: body}}, nil
	}}

	result := StreamText(context.Background(), model, streamRetryTestOptions(WithInclude(Include{RequestBody: true}))...)

	var starts []StreamStartStep
	for part := range result.FullStream() {
		if start, ok := part.(StreamStartStep); ok {
			starts = append(starts, start)
		}
	}

	require.Len(t, starts, 1)
	require.NotNil(t, starts[0].Request)
	assert.Equal(t, body, starts[0].Request.Body)
}
