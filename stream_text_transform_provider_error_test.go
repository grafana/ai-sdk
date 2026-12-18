package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_TransformProviderErrorOutcome(t *testing.T) {
	recovered := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered provider error"})
	failed := provider.NewAPICallError(provider.APICallErrorOptions{Message: "terminal provider error"})
	observed := errors.New("redacted provider error")
	for _, tc := range []struct {
		name      string
		parts     []provider.StreamPart
		filter    bool
		buffer    bool
		cancel    bool
		wantErr   error
		wantCount int
	}{
		{name: "recovered error remains observable", wantCount: 1},
		{name: "buffered recovered error at overall finish stays observational", buffer: true, wantCount: 1},
		{name: "abort with a pending error", cancel: true, wantCount: 1},
		{name: "next error opens a new recovery window", parts: []provider.StreamPart{{Type: provider.PartError, APICallError: failed}}, wantErr: failed, wantCount: 2},
		{name: "filtering a fatal error does not recover the invocation", filter: true,
			parts: []provider.StreamPart{{Type: provider.PartError, APICallError: failed, Disposition: provider.StreamFatalFailure},
				{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}}, wantErr: failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			parts := []provider.StreamPart{
				{Type: provider.PartError, APICallError: recovered},
				{Type: provider.PartTextStart, ID: "text"},
				{Type: provider.PartTextDelta, ID: "text", Delta: "answer"},
				{Type: provider.PartTextEnd, ID: "text"},
				{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
			}
			model := streamErrorModel(append(parts, tc.parts...)...)
			var pending []TextStreamPart
			var inputs, chunks, notifications []error
			result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")),
				WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						switch p := part.(type) {
						case StreamError:
							inputs = append(inputs, p.Error)
							if tc.filter {
								return nil
							}
							part = StreamError{Error: observed}
							if tc.buffer {
								pending = append(pending, part)
								return nil
							}
						case StreamFinish:
							for _, entry := range pending {
								emit(entry)
							}
						}
						emit(part)
						return nil
					}}
				}),
				OnChunk(func(state OnChunkState) {
					if part, ok := state.Chunk.(StreamError); ok {
						chunks = append(chunks, part.Error)
					}
				}),
				OnError(func(err error) {
					notifications = append(notifications, err)
					if tc.cancel {
						cancel()
					}
				}),
			)
			var streamErrors []error
			for _, part := range collectLifecycleParts(result) {
				if part, ok := part.(StreamError); ok {
					streamErrors = append(streamErrors, part.Error)
				}
			}
			require.NotEmpty(t, inputs)
			assert.Same(t, recovered, inputs[0])
			assert.Len(t, streamErrors, tc.wantCount)
			for _, got := range streamErrors {
				assert.Same(t, observed, got)
			}
			assert.Equal(t, streamErrors, chunks)
			assert.Equal(t, streamErrors, notifications)
			assert.Equal(t, tc.wantErr, result.Err())
			if tc.cancel {
				assert.ErrorIs(t, result.abortError(), context.Canceled)
				assert.Empty(t, result.Steps())
			} else {
				require.Len(t, result.Steps(), 1)
				assert.Equal(t, "answer", result.Text())
			}
		})
	}
}

func TestStreamText_TransformFatalProviderErrorPrecedesProjectionFailure(t *testing.T) {
	fatal := provider.NewAPICallError(provider.APICallErrorOptions{Message: "fatal stream failure"})
	convertErr := errors.New("tool result projection failed")
	model := streamErrorModel(
		provider.StreamPart{Type: provider.PartError, APICallError: fatal, Disposition: provider.StreamFatalFailure},
		provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "tool", ProviderExecuted: true, Result: json.RawMessage(`42`)},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	)
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
		WithTools(ToolSet{"tool": {ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) { return nil, convertErr }}}),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				if _, ok := part.(StreamError); !ok {
					emit(part)
				}
				return nil
			}}
		}),
	)
	parts := collectLifecycleParts(result)
	got, ok := parts[len(parts)-1].(StreamError)
	require.True(t, ok)
	assert.ErrorIs(t, got.Error, convertErr)
	assert.Same(t, fatal, result.Err())
	assert.Empty(t, result.Steps())
}
