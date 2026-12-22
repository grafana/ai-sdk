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

func TestStreamText_TransformPacingDoesNotSpendModelOutputBudget(t *testing.T) {
	const hookDelay = 120 * time.Millisecond
	const chunkTimeout = 30 * time.Millisecond
	for _, tc := range []struct {
		name   string
		finish bool
	}{
		{name: "queued provider finish", finish: true},
		{name: "provider stall with pings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
					parts := make(chan provider.StreamPart, 4)
					parts <- provider.StreamPart{Type: provider.PartTextStart, ID: "text"}
					parts <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text", Delta: "visible"}
					if tc.finish {
						parts <- provider.StreamPart{Type: provider.PartTextEnd, ID: "text"}
						parts <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: new(7)}}}
						close(parts)
					} else {
						go func() {
							defer close(parts)
							ticker := time.NewTicker(10 * time.Millisecond)
							defer ticker.Stop()
							for {
								select {
								case <-ctx.Done():
									return
								case <-ticker.C:
								}
								select {
								case parts <- provider.StreamPart{Type: provider.PartPing}:
								case <-ctx.Done():
									return
								}
							}
						}()
					}
					return &provider.StreamResult{Stream: parts}, nil
				}}
				start := time.Now()
				var abortedAt time.Time
				result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
					WithTimeout(TimeoutConfig{Chunk: chunkTimeout, Total: time.Second}),
					OnAbort(func(OnAbortState) { abortedAt = time.Now() }),
					WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
						return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
							if _, ok := part.(StreamTextDelta); ok {
								time.Sleep(hookDelay)
							}
							emit(part)
							return nil
						}}
					}),
				)
				parts := collectLifecycleParts(result)
				assert.Contains(t, parts, StreamTextDelta{ID: "text", Text: "visible"})
				if tc.finish {
					assert.True(t, abortedAt.IsZero())
					require.NoError(t, result.Err())
					require.Len(t, result.Steps(), 1)
					assert.Equal(t, provider.FinishReasonStop, result.FinishReason().Unified)
					assert.Equal(t, new(7), result.TotalUsage().InputTokens.Total)
				} else {
					assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
					assert.Equal(t, hookDelay+chunkTimeout, abortedAt.Sub(start))
				}
			})
		})
	}
}

func TestStreamText_TransformStartStopPreservesInitialHistoryValidation(t *testing.T) {
	ui := []UIMessage{
		{Role: RoleAssistant, Parts: []Part{ToolInvocationPart{
			ToolCallID: "call", ToolName: "lookup", State: ToolStateOutputAvailable, Input: json.RawMessage(`{}`), Output: json.RawMessage(`42`),
		}}},
		{Role: RoleSystem, Parts: []Part{TextPart{Text: "not allowed"}}},
	}
	for _, tc := range []struct {
		name    string
		history StreamOption
		allow   bool
	}{
		{name: "model messages", history: WithModelMessages(provider.NewSystemMessage("not allowed"))},
		{name: "UI messages", history: WithMessages(ui...)},
		{name: "trusted UI messages still stop without conversion", history: WithMessages(ui...), allow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := streamErrorModel()
			var conversions int
			result := StreamText(t.Context(), model, tc.history, WithAllowSystemInMessages(tc.allow),
				WithTools(ToolSet{"lookup": {ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) {
					conversions++
					return nil, nil
				}}}),
				WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if _, ok := part.(StreamStart); ok {
							opts.StopStream()
						}
						emit(part)
						return nil
					}}
				}),
			)
			assert.Equal(t, []TextStreamPart{StreamStart{}}, collectLifecycleParts(result))
			assert.Zero(t, conversions)
			assert.Zero(t, model.callCount)
			if tc.allow {
				assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
			} else {
				assert.ErrorContains(t, result.Err(), systemMessagesNotAllowed)
			}
		})
	}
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
