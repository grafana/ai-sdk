package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_TransformToolDeadlineDoesNotAbortSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := streamErrorModel(
			provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "lookup", Input: `{}`},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
		)
		var executionErr, transformInput error
		var aborted bool
		maskedError := errors.New("lookup took too long")
		result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("lookup")),
			WithTimeout(TimeoutConfig{Chunk: 10 * time.Millisecond, Tool: time.Second}),
			WithTools(ToolSet{"lookup": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions, emit func(json.RawMessage) error) error {
				if err := emit(json.RawMessage(`"preliminary"`)); err != nil {
					return err
				}
				<-ctx.Done()
				return ctx.Err()
			}}}),
			OnToolCallFinish(func(state OnToolCallFinishState) { executionErr = state.Error }),
			OnAbort(func(OnAbortState) { aborted = true }),
			WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
				return StreamTextTransformer{Transform: func(ctx context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
					if p, ok := part.(StreamToolError); ok {
						transformInput = p.Error
						if err := ctx.Err(); err != nil {
							return err
						}
						p.Error = maskedError
						part = p
					}
					emit(part)
					return nil
				}}
			}),
		)
		parts := collectLifecycleParts(result)
		require.NoError(t, result.Err())
		assert.False(t, aborted)
		assert.ErrorIs(t, executionErr, context.DeadlineExceeded)
		assert.ErrorIs(t, transformInput, context.DeadlineExceeded)
		var preliminary, failures int
		for _, part := range parts {
			switch p := part.(type) {
			case StreamToolResult:
				if p.Preliminary {
					preliminary++
				}
			case StreamToolError:
				failures++
				assert.Same(t, maskedError, p.Error)
			}
		}
		assert.Equal(t, 1, preliminary)
		assert.Equal(t, 1, failures)
		assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
		outputs := promptToolOutputs(result.ResponseMessages())
		require.Contains(t, outputs, "call")
		assert.Equal(t, provider.ToolOutputErrorText, outputs["call"].Type)
		assert.Equal(t, maskedError.Error(), outputs["call"].Text)
	})
}

func TestStreamText_TransformCannotRecoverInterruptedProviderStep(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "interrupted provider error"})
	for _, tc := range []struct {
		name    string
		pending bool
	}{
		{name: "finish only"},
		{name: "unrecovered pending error", pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.StreamPart{
				{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "lookup", Input: `{}`},
				{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "lookup", ProviderExecuted: true, Result: json.RawMessage(`"provider output"`)},
			}
			if tc.pending {
				parts = append(parts, provider.StreamPart{Type: provider.PartError, APICallError: failure})
			}
			m := streamErrorModel(append(parts, provider.StreamPart{
				Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonInterrupted},
				Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: new(7)}},
			})...)
			executions := 0
			result := StreamText(t.Context(), m, WithModelMessages(provider.UserText("lookup")), WithStopWhen(StepCountIs(2)),
				WithTools(ToolSet{"lookup": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					executions++
					return json.RawMessage(`null`), nil
				}}}),
				WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						switch p := part.(type) {
						case StreamError:
							return nil
						case StreamFinishStep:
							p.FinishReason.Unified = provider.FinishReasonStop
							part = p
						case StreamFinish:
							p.FinishReason.Unified = provider.FinishReasonStop
							part = p
						}
						emit(part)
						return nil
					}}
				}),
			)
			for _, p := range collectLifecycleParts(result) {
				assert.IsNotType(t, StreamError{}, p)
			}
			assert.Equal(t, 1, m.callCount)
			assert.Zero(t, executions)
			require.Len(t, result.Steps(), 1)
			assert.Equal(t, provider.FinishReasonStop, result.FinishReason().Unified)
			assert.Equal(t, new(7), result.TotalUsage().InputTokens.Total)
			if tc.pending {
				assert.Same(t, failure, result.Err())
			} else {
				assert.NoError(t, result.Err())
			}
		})
	}
}
