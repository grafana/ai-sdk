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

func TestStreamText_TransformStopDisarmsSourceDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  TimeoutConfig
	}{
		{name: "first chunk", cfg: TimeoutConfig{FirstChunk: time.Second}},
		{name: "step", cfg: TimeoutConfig{Step: time.Second}},
		{name: "total still applies", cfg: TimeoutConfig{Total: time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: projectionParts(provider.StreamPart{Type: provider.PartResponseMeta})}, nil
				}}
				var flushed, aborted bool
				result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithTimeout(tc.cfg),
					OnAbort(func(OnAbortState) { aborted = true }),
					WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
						return StreamTextTransformer{
							Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
								if _, ok := part.(StreamStartStep); ok {
									opts.StopStream()
									time.Sleep(2 * time.Second)
								}
								emit(part)
								return nil
							},
							Flush: func(context.Context, func(TextStreamPart)) error { flushed = true; return nil },
						}
					}),
				)
				parts := collectLifecycleParts(result)
				if tc.cfg.Total > 0 {
					assert.True(t, aborted)
					assert.False(t, flushed)
					assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
				} else {
					assert.False(t, aborted)
					assert.True(t, flushed)
					assert.IsType(t, StreamStartStep{}, parts[len(parts)-1])
					assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
				}
			})
		})
	}
}

func TestStreamText_TransformFailureReleasesPacedHook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("downstream transform failed")
		model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: textStreamParts("hello world ")}, nil
		}}
		var aborted, flushed bool
		started := time.Now()
		result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
			OnAbort(func(OnAbortState) { aborted = true }),
			WithStreamTransforms(SmoothStream(WithSmoothStreamDelay(time.Hour)), func(StreamTextTransformOptions) StreamTextTransformer {
				return StreamTextTransformer{
					Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if _, ok := part.(StreamTextDelta); ok {
							return failure
						}
						emit(part)
						return nil
					},
					Flush: func(context.Context, func(TextStreamPart)) error { flushed = true; return nil },
				}
			}),
		)
		parts := collectLifecycleParts(result)
		assert.ErrorIs(t, result.Err(), failure)
		assert.IsType(t, StreamError{}, parts[len(parts)-1])
		assert.Less(t, time.Since(started), time.Hour)
		assert.False(t, aborted)
		assert.False(t, flushed)
	})
}

func TestStreamText_TransformEarlyTermination(t *testing.T) {
	setupFailure := errors.New("setup failed")
	for _, tc := range []struct {
		name         string
		validation   []StreamOption
		invalid      string
		failure      error
		stop, cancel bool
	}{
		{name: "invalid concurrency", validation: []StreamOption{WithToolCallConcurrency(0)}, invalid: "toolCallConcurrency must be >= 1"},
		{name: "invalid output limit", validation: []StreamOption{WithMaxOutputTokens(0)}, invalid: "maxOutputTokens must be >= 1"},
		{name: "system message in initial history", validation: []StreamOption{WithModelMessages(provider.NewSystemMessage("no"), provider.UserText("hi"))}, invalid: systemMessagesNotAllowed},
		{name: "invalid tool route", validation: []StreamOption{WithTools(ToolSet{"lookup": {}}), WithToolRoutes(ToolRoutes{"missing": {Direct: true}})}, invalid: `unknown tool "missing"`},
		{name: "conflicting tool executors", validation: []StreamOption{WithTools(ToolSet{"lookup": {
			Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) { return nil, nil },
			ExecuteStream: func(context.Context, json.RawMessage, ToolExecutionOptions, func(json.RawMessage) error) error {
				return nil
			},
		}})}, invalid: "has both Execute and ExecuteStream"},
		{name: "filtered empty stream"},
		{name: "filtered setup failure", failure: setupFailure},
		{name: "stop on setup failure flushes", failure: setupFailure, stop: true},
		{name: "cancellation while filtering setup failure aborts", failure: setupFailure, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				if tc.failure != nil {
					return nil, tc.failure
				}
				return &provider.StreamResult{Stream: projectionParts()}, nil
			}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var flushed, ended bool
			var aborts int
			opts := []StreamOption{WithModelMessages(provider.UserText("hi")),
				WithMaxRetries(0), OnFinish(func(OnFinishState) { ended = true }),
				OnAbort(func(OnAbortState) { aborts++ }),
				WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{
						Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
							if _, ok := part.(StreamError); ok {
								if tc.stop {
									opts.StopStream()
								}
								if tc.cancel {
									cancel()
									return context.Canceled
								}
								return nil
							}
							emit(part)
							return nil
						},
						Flush: func(_ context.Context, emit func(TextStreamPart)) error {
							flushed = true
							emit(StreamCustom{Kind: "flushed"})
							return nil
						},
					}
				}),
			}
			result := StreamText(ctx, model, append(opts, tc.validation...)...)
			parts := collectLifecycleParts(result)
			switch {
			case tc.invalid != "":
				assert.Zero(t, model.callCount)
				assert.ErrorContains(t, result.Err(), tc.invalid)
			case tc.cancel:
				assert.Equal(t, 1, model.callCount)
				assert.Equal(t, 1, aborts)
				assert.Contains(t, parts, StreamAbort{Reason: context.Canceled.Error()})
				assert.ErrorIs(t, result.abortError(), context.Canceled)
			default:
				assert.Equal(t, 1, model.callCount)
				assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
			}
			wantFlush := tc.invalid == "" && !tc.cancel
			assert.Equal(t, wantFlush, flushed)
			if wantFlush {
				assert.Contains(t, parts, StreamCustom{Kind: "flushed"})
			}
			for _, part := range parts {
				assert.IsNotType(t, StreamError{}, part)
				assert.IsNotType(t, StreamFinish{}, part)
			}
			assert.Empty(t, result.Steps())
			assert.False(t, ended)
		})
	}
}

func TestStreamText_TransformFiltersContinuationSetupFailure(t *testing.T) {
	recovered := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered first call error"})
	for _, tc := range []struct {
		name            string
		invalidLimit    bool
		stop            bool
		firstCallError  bool
		modelCalls      int
		wantErrorEvents int
	}{
		{name: "provider setup stops", stop: true, modelCalls: 2},
		{name: "provider setup filters without stop", modelCalls: 2},
		{name: "first step recovers before filtered setup error", firstCallError: true, modelCalls: 2, wantErrorEvents: 1},
		{name: "prepare step output limit", invalidLimit: true, stop: true, modelCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{}
			model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				if model.callCount == 1 {
					if tc.firstCallError {
						return &provider.StreamResult{Stream: projectionParts(
							provider.StreamPart{Type: provider.PartError, APICallError: recovered},
							provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "echo-1", ToolName: "echo", Input: `{}`},
							provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
						)}, nil
					}
					return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{}`)}, nil
				}
				return nil, errors.New("continuation setup failed")
			}
			tools := ToolSet{"echo": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"done"`), nil
			}}}
			var finishes, errorsReported int
			var flushed bool
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				WithMaxRetries(0), WithStopWhen(StepCountIs(2)), WithTools(tools),
				OnError(func(error) { errorsReported++ }),
				WithPrepareStep(func(s PrepareStepState) (*PrepareStepResult, error) {
					if s.StepNumber == 1 && tc.invalidLimit {
						return &PrepareStepResult{MaxOutputTokens: new(0)}, nil
					}
					return nil, nil
				}),
				OnFinish(func(s OnFinishState) {
					finishes++
					assert.Equal(t, provider.FinishReasonToolCalls, s.FinishReason.Unified)
				}),
				WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{
						Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
							if e, ok := part.(StreamError); ok && e.Error != recovered {
								if tc.stop {
									opts.StopStream()
								}
							} else {
								emit(part)
							}
							return nil
						},
						Flush: func(context.Context, func(TextStreamPart)) error { flushed = true; return nil },
					}
				}),
			)
			parts := collectLifecycleParts(result)
			assert.Equal(t, tc.modelCalls, model.callCount)
			assert.True(t, flushed)
			assert.Equal(t, 1, finishes)
			assert.Equal(t, tc.wantErrorEvents, errorsReported)
			var errorEvents []error
			for _, part := range parts {
				if e, ok := part.(StreamError); ok {
					errorEvents = append(errorEvents, e.Error)
					assert.Same(t, recovered, e.Error)
				}
				assert.IsNotType(t, StreamFinish{}, part)
			}
			assert.Len(t, errorEvents, tc.wantErrorEvents)
			assert.NoError(t, result.Err())
			assert.Len(t, result.Steps(), 1)
			assert.Equal(t, provider.FinishReasonOther, result.FinishReason().Unified)
			assert.IsType(t, StreamFinishStep{}, parts[len(parts)-1])
		})
	}
}

func TestStreamText_TransformStopBeforeModelDoesNotRecordSyntheticStep(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return nil, errors.New("unexpected model invocation")
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
		WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				emit(part)
				if _, ok := part.(StreamStart); ok {
					opts.StopStream()
					emit(StreamStartStep{})
					emit(StreamFinishStep{})
				}
				return nil
			}}
		}),
	)
	collectLifecycleParts(result)
	assert.Zero(t, model.callCount)
	assert.Empty(t, result.Steps())
	assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
}

func TestStreamText_TransformExplicitEmptyResponseMetadata(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: projectionParts(
			provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: "original", ModelID: "original-model", ResponseHeaders: map[string]string{"example": "original"}},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		)}, nil
	}}
	var step OnStepFinishState
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
		OnStepFinish(func(state OnStepFinishState) { step = state }),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				if p, ok := part.(StreamFinishStep); ok {
					p.Response = &provider.ResponseMetadata{}
					part = p
				}
				emit(part)
				return nil
			}}
		}),
	)
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	finish, ok := parts[len(parts)-2].(StreamFinishStep)
	require.True(t, ok)
	require.NotNil(t, finish.Response)
	assert.Equal(t, *finish.Response, step.Response.ResponseMetadata)
	assert.Equal(t, step.Response, result.Response())
	assert.Equal(t, map[string]string{"example": "original"}, result.Response().Headers)
}

func TestStreamText_TransformAbortDoesNotRecordFailedConversion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	executionCount, conversionCount := 0, 0
	tools := ToolSet{"echo": {
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executionCount++
			return json.RawMessage(`"done"`), nil
		},
		ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) {
			conversionCount++
			cancel()
			return nil, errors.New("conversion interrupted")
		},
	}}
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{}`)}, nil
	}}
	var finishedStep, aborted bool
	var abortSteps []StepResult
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), WithTools(tools),
		OnStepFinish(func(OnStepFinishState) { finishedStep = true }),
		OnAbort(func(state OnAbortState) { aborted, abortSteps = true, state.Steps }),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }),
	)
	parts := collectLifecycleParts(result)
	assert.Equal(t, 1, executionCount)
	assert.Equal(t, 1, conversionCount)
	assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
	assert.False(t, finishedStep)
	assert.True(t, aborted)
	assert.Empty(t, abortSteps)
	assert.Empty(t, result.Steps())
}

func TestStreamText_TransformAbortDoesNotRecordUnconvertedToolResult(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var executions, conversions, finishedSteps int
	tools := ToolSet{"echo": {
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return json.RawMessage(`"done"`), nil
		},
		ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) {
			conversions++
			return &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "converted"}, nil
		},
	}}
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{}`)}, nil
	}}
	var abortSteps []StepResult
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), WithTools(tools),
		OnStepFinish(func(OnStepFinishState) { finishedSteps++ }),
		OnAbort(func(state OnAbortState) { abortSteps = state.Steps }),
		OnChunk(func(state OnChunkState) {
			if _, ok := state.Chunk.(StreamFinishStep); ok {
				cancel()
			}
		}),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }),
	)
	parts := collectLifecycleParts(result)
	assert.Equal(t, 1, executions)
	assert.Zero(t, conversions)
	assert.Zero(t, finishedSteps)
	assert.Empty(t, abortSteps)
	assert.Empty(t, result.Steps())
	assert.Empty(t, result.ResponseMessages())
	assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
}

func TestStreamText_TransformStopSkipsQueuedTools(t *testing.T) {
	for _, resumed := range []bool{false, true} {
		name := "fresh calls"
		if resumed {
			name = "resumed approvals"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: projectionParts(
						provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "a", ToolName: "first", Input: `{}`},
						provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "b", ToolName: "second", Input: `{}`},
						provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
					)}, nil
				}}
				var started []string
				var secondRan bool
				tools := ToolSet{
					"first": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions, emit func(json.RawMessage) error) error {
						if err := emit(json.RawMessage(`"first"`)); err != nil {
							return err
						}
						<-ctx.Done()
						return ctx.Err()
					}},
					"second": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						secondRan = true
						return nil, nil
					}},
				}
				messages := []provider.Message{provider.UserText("hi")}
				if resumed {
					messages = append(messages, provider.NewAssistantMessage(
						provider.ToolCallPart("a", "first", json.RawMessage(`{}`)),
						provider.ToolCallPart("b", "second", json.RawMessage(`{}`)),
						provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "aa", ToolCallID: "a", ToolName: "first"},
						provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "bb", ToolCallID: "b", ToolName: "second"},
					), provider.NewToolMessage(provider.ToolApprovalResponsePart("aa", true, ""), provider.ToolApprovalResponsePart("bb", true, "")))
				}
				result := StreamText(t.Context(), model, WithModelMessages(messages...), WithTools(tools), WithToolCallConcurrency(1),
					OnToolCallStart(func(state OnToolCallStartState) { started = append(started, state.ToolCall.ToolCallID) }),
					WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
						return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
							emit(part)
							if p, ok := part.(StreamToolResult); ok && p.Preliminary {
								opts.StopStream()
							}
							return nil
						}}
					}),
				)
				parts := collectLifecycleParts(result)
				assert.Equal(t, []string{"a"}, started)
				assert.False(t, secondRan)
				assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
				assert.IsType(t, StreamToolResult{}, parts[len(parts)-1])
				if resumed {
					assert.Zero(t, model.callCount)
					assert.NotContains(t, promptToolOutputs(result.ResponseMessages()), "b")
				}
			})
		})
	}
}
