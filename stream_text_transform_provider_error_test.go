package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func TestStreamText_TransformCannotHideRecoveredToolChoiceViolation(t *testing.T) {
	observed := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered provider error"})
	redacted := errors.New("redacted error")
	for _, tc := range []struct {
		name   string
		filter bool
	}{
		{name: "filtered", filter: true},
		{name: "rewritten"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := streamErrorModel(
				provider.StreamPart{Type: provider.PartError, APICallError: observed},
				provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
			)
			var notifications []error
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				WithTools(ToolSet{"echo": {Description: "tool"}}), WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceRequired}),
				OnError(func(err error) { notifications = append(notifications, err) }),
				WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if _, ok := part.(StreamError); ok {
							if tc.filter {
								return nil
							}
							part = StreamError{Error: redacted}
						}
						emit(part)
						return nil
					}}
				}),
			)
			collectLifecycleParts(result)
			assert.ErrorContains(t, result.Err(), "tool choice required")
			assert.Equal(t, provider.FinishReasonError, result.FinishReason().Unified)
			assert.Equal(t, 1, model.callCount)
			if tc.filter {
				assert.Empty(t, notifications)
			} else {
				assert.Equal(t, []error{redacted, redacted}, notifications)
			}
		})
	}
}

type transformMessageMatchingError struct{ error }

func (e transformMessageMatchingError) Is(target error) bool { return e.Error() == target.Error() }

func TestStreamText_TransformBufferedErrorIsNotTheContinuationSetupFailure(t *testing.T) {
	redacted := errors.New("redacted setup error")
	for _, tc := range []struct {
		name         string
		atFlush      bool
		sameErr      bool
		matchMessage bool
		keep         bool
		wrap         bool
		join         bool
		rewrite      bool
	}{
		{name: "release recovered error during setup hook"},
		{name: "release recovered error only at EOF", atFlush: true},
		{name: "later setup reuses the same error object", atFlush: true, sameErr: true},
		{name: "earlier error matches the setup message without its cause", atFlush: true, sameErr: true, matchMessage: true},
		{name: "setup error survives unchanged", keep: true},
		{name: "setup error survives through a wrapper", wrap: true},
		{name: "setup error survives through joined causes", join: true},
		{name: "unrelated replacement is notification only", rewrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recovered := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered first call error"})
			setupErr := errors.New("continuation setup failed")
			if tc.sameErr {
				setupErr = recovered
			}
			model := &mockModel{}
			model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				if model.callCount > 1 {
					return nil, setupErr
				}
				return &provider.StreamResult{Stream: projectionParts(
					provider.StreamPart{Type: provider.PartError, APICallError: recovered},
					provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "echo-1", ToolName: "echo", Input: `{}`},
					provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
				)}, nil
			}
			tools := ToolSet{"echo": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"done"`), nil
			}}}
			var finishes, flushes int
			var displayed []error
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				WithMaxRetries(0), WithStopWhen(StepCountIs(2)), WithTools(tools),
				OnError(func(err error) { displayed = append(displayed, err) }), OnFinish(func(OnFinishState) { finishes++ }),
				WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
					var buffered StreamError
					return StreamTextTransformer{
						Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
							if e, ok := part.(StreamError); ok {
								switch {
								case model.callCount == 1:
									buffered = e
									if tc.matchMessage {
										buffered.Error = transformMessageMatchingError{e.Error}
									}
								case tc.keep:
									emit(part)
								case tc.wrap:
									emit(StreamError{Error: fmt.Errorf("setup: %w", e.Error)})
								case tc.join:
									emit(StreamError{Error: errors.Join(redacted, e.Error)})
								case tc.rewrite:
									emit(StreamError{Error: redacted})
								case !tc.atFlush:
									emit(buffered)
								}
								return nil
							}
							emit(part)
							return nil
						},
						Flush: func(_ context.Context, emit func(TextStreamPart)) error {
							flushes++
							if tc.atFlush {
								emit(buffered)
							}
							return nil
						},
					}
				}),
			)
			parts := collectLifecycleParts(result)
			assert.Equal(t, 2, model.callCount)
			assert.Len(t, result.Steps(), 1)
			require.Len(t, displayed, 1)
			if tc.keep || tc.wrap || tc.join {
				assert.ErrorIs(t, displayed[0], setupErr)
				assert.ErrorIs(t, result.Err(), setupErr)
				if tc.keep {
					assert.Same(t, setupErr, displayed[0])
					assert.Same(t, setupErr, result.Err())
				}
				assert.Zero(t, finishes)
				return
			}
			switch {
			case tc.rewrite:
				assert.Same(t, redacted, displayed[0])
			case tc.matchMessage:
				assert.EqualError(t, displayed[0], recovered.Error())
			default:
				assert.Same(t, recovered, displayed[0])
			}
			assert.NoError(t, result.Err())
			assert.Equal(t, 1, finishes)
			assert.Equal(t, 1, flushes)
			assert.Equal(t, provider.FinishReasonOther, result.FinishReason().Unified)
			for _, part := range parts {
				assert.IsNotType(t, StreamFinish{}, part)
			}
		})
	}
}

func TestStreamText_TransformStopPreservesConfirmedProviderFailure(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "failed provider stream"})
	for _, tc := range []struct {
		name         string
		earlierStep  bool
		fatal        bool
		finish       provider.UnifiedFinishReason
		nativeFinish bool
		priorFinish  bool
		stopAtEOF    bool
		wantErr      error
	}{
		{name: "fatal failure on first step", fatal: true, wantErr: failure},
		{name: "fatal failure on continuation", earlierStep: true, fatal: true, wantErr: failure},
		{name: "native failed finish on continuation", earlierStep: true, finish: provider.FinishReasonLength, nativeFinish: true, wantErr: failure},
		{name: "pending error confirmed by an error finish", finish: provider.FinishReasonError, wantErr: failure},
		{name: "pending error confirmed by interrupted continuation", earlierStep: true, finish: provider.FinishReasonInterrupted, wantErr: failure},
		{name: "pending error confirmed by source EOF", stopAtEOF: true, wantErr: failure},
		{name: "pending recoverable error on continuation", earlierStep: true},
		{name: "new pending error after an earlier finish can still recover", earlierStep: true, priorFinish: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{}
			model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				if tc.earlierStep && model.callCount == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{}`)}, nil
				}
				var parts []provider.StreamPart
				if tc.priorFinish {
					parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}})
				}
				part := provider.StreamPart{Type: provider.PartError, APICallError: failure}
				if tc.fatal {
					part.Disposition = provider.StreamFatalFailure
				}
				parts = append(parts, part)
				if tc.finish != "" {
					finish := provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: tc.finish}}
					if tc.nativeFinish {
						finish.Disposition = provider.StreamNativeFailedFinish
					}
					parts = append(parts, finish, provider.StreamPart{Type: provider.PartPing})
				}
				return &provider.StreamResult{Stream: projectionParts(parts...)}, nil
			}
			tools := ToolSet{"echo": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"done"`), nil
			}}}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				WithMaxRetries(0), WithStopWhen(StepCountIs(2)), WithTools(tools),
				WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						switch part.(type) {
						case StreamError:
							if tc.finish == "" && !tc.stopAtEOF {
								opts.StopStream()
							}
						case StreamPing:
							opts.StopStream()
						case StreamFinishStep:
							if tc.stopAtEOF {
								opts.StopStream()
							} else {
								emit(part)
							}
						default:
							emit(part)
						}
						return nil
					}}
				}),
			)
			for _, part := range collectLifecycleParts(result) {
				assert.IsNotType(t, StreamError{}, part)
				assert.IsNotType(t, StreamFinish{}, part)
			}
			assert.ErrorIs(t, result.Err(), tc.wantErr)
			if tc.earlierStep {
				require.Len(t, result.Steps(), 1)
				assert.Len(t, result.ToolResults(), 1)
				assert.Equal(t, 2, model.callCount)
			} else {
				assert.Empty(t, result.Steps())
				assert.Equal(t, 1, model.callCount)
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
