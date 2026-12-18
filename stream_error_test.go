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

func streamErrorModel(parts ...provider.StreamPart) *mockModel {
	return &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		ch := make(chan provider.StreamPart, len(parts))
		for _, p := range parts {
			ch <- p
		}
		close(ch)
		return &provider.StreamResult{Stream: ch}, nil
	}}
}

func TestStreamError_Collectors(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "observed error", StatusCode: 529})
	for _, tc := range []struct {
		name        string
		errorEvent  bool
		finish      provider.FinishReason
		disposition provider.StreamDisposition
		wantErr     bool
	}{
		{name: "recovered stop", errorEvent: true, finish: provider.FinishReason{Unified: provider.FinishReasonStop}},
		{name: "native failed length", errorEvent: true, finish: provider.FinishReason{Unified: provider.FinishReasonLength, Raw: "max_output_tokens"}, disposition: provider.StreamNativeFailedFinish, wantErr: true},
		{name: "native failed length without event stays unchanged", finish: provider.FinishReason{Unified: provider.FinishReasonLength, Raw: "max_output_tokens"}, disposition: provider.StreamNativeFailedFinish},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.StreamPart{
				{Type: provider.PartTextStart, ID: "t"},
				{Type: provider.PartTextDelta, ID: "t", Delta: "visible"},
			}
			if tc.errorEvent {
				parts = append(parts, provider.StreamPart{Type: provider.PartError, APICallError: failure})
			}
			parts = append(parts,
				provider.StreamPart{Type: provider.PartTextDelta, ID: "t", Delta: " output"},
				provider.StreamPart{Type: provider.PartTextEnd, ID: "t"},
				provider.StreamPart{Type: provider.PartFinish, FinishReason: &tc.finish, Disposition: tc.disposition, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: new(7)}}},
			)
			for _, collect := range []struct {
				name string
				run  func(*mockModel) (*GenerateTextResult, error)
			}{
				{"generate", func(m *mockModel) (*GenerateTextResult, error) {
					return GenerateText(t.Context(), m, WithModelMessages(provider.UserText("hi")))
				}},
				{"agent", func(m *mockModel) (*GenerateTextResult, error) {
					return NewToolLoopAgent(m).Generate(t.Context(), WithAgentModelMessages(provider.UserText("hi")))
				}},
			} {
				t.Run(collect.name, func(t *testing.T) {
					m := streamErrorModel(parts...)
					got, err := collect.run(m)
					assert.Equal(t, 1, m.callCount)
					if tc.wantErr {
						assert.Nil(t, got)
						assert.Same(t, failure, err)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, "visible output", got.Text)
					assert.Equal(t, tc.finish, got.FinishReason)
					assert.Equal(t, new(7), got.Usage.InputTokens.Total)
				})
			}
		})
	}
}

func TestStreamError_CancelBeforeRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "observed error"})
	m := streamErrorModel(
		provider.StreamPart{Type: provider.PartError, APICallError: failure},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	)
	result := StreamText(ctx, m, WithModelMessages(provider.UserText("hi")), OnError(func(error) { cancel() }))
	var events []error
	aborts, finishes := 0, 0
	for p := range result.FullStream() {
		switch p := p.(type) {
		case StreamError:
			events = append(events, p.Error)
		case StreamAbort:
			aborts++
		case StreamFinish, StreamFinishStep:
			finishes++
		}
	}
	require.Len(t, events, 1)
	assert.Same(t, failure, events[0])
	assert.Equal(t, 1, aborts)
	assert.Zero(t, finishes)
	assert.NoError(t, result.Err())
	assert.ErrorIs(t, result.abortError(), context.Canceled)
}

func TestStreamError_FailedStepDoesNotContinueWithResolvedTools(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "failed tool stream"})
	m := streamErrorModel(
		provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "tool", Input: `{}`},
		provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "tool", Result: json.RawMessage(`{"ok":true}`)},
		provider.StreamPart{Type: provider.PartError, APICallError: failure},
		provider.StreamPart{
			Type: provider.PartFinish, Disposition: provider.StreamNativeFailedFinish,
			FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls},
		},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	)
	approvals, executions := 0, 0
	result := StreamText(t.Context(), m, WithModelMessages(provider.UserText("hi")), WithStopWhen(StepCountIs(3)), WithTools(ToolSet{"tool": {
		NeedsApproval: ApprovalIf(func(json.RawMessage, ToolExecutionOptions) (bool, error) {
			approvals++
			return true, nil
		}),
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return json.RawMessage(`null`), nil
		},
	}}))
	for range result.FullStream() {
	}
	assert.Same(t, failure, result.Err())
	assert.Equal(t, 1, m.callCount)
	assert.Zero(t, approvals)
	assert.Zero(t, executions)
	require.Len(t, result.Steps(), 1)
	assert.Len(t, result.Steps()[0].ToolResults, 1)
	assert.Equal(t, provider.FinishReasonStop, result.FinishReason().Unified)
}

func TestStreamError_BoundedToolSchedulerFollowsStepOutcome(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "stream failure"})
	for _, tc := range []struct {
		name        string
		disposition provider.StreamDisposition
		wantCalls   []string
		wantErr     error
	}{
		{name: "recovered", wantCalls: []string{"first", "second"}},
		{name: "fatal", disposition: provider.StreamFatalFailure, wantErr: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := streamErrorModel(
				provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "first", ToolName: "tool", Input: `{}`},
				provider.StreamPart{Type: provider.PartError, Disposition: tc.disposition, APICallError: failure},
				provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "second", ToolName: "tool", Input: `{}`},
				provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
			)
			var calls []string
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				WithToolCallConcurrency(1), WithStopWhen(StepCountIs(1)), WithTools(ToolSet{"tool": {
					Execute: func(_ context.Context, _ json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
						calls = append(calls, opts.ToolCallID)
						return json.RawMessage(`null`), nil
					},
				}}))
			for range result.FullStream() {
			}
			assert.Equal(t, tc.wantErr, result.Err())
			assert.Equal(t, tc.wantCalls, calls)
			assert.Len(t, result.ToolResults(), len(tc.wantCalls))
			assert.Equal(t, 1, model.callCount)
		})
	}
}

func TestStreamError_FatalPrecedesLaterToolResultConversionFailure(t *testing.T) {
	fatal := provider.NewAPICallError(provider.APICallErrorOptions{Message: "fatal stream failure"})
	convertErr := errors.New("tool result conversion failed")
	m := streamErrorModel(
		provider.StreamPart{Type: provider.PartError, Disposition: provider.StreamFatalFailure, APICallError: fatal},
		provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "tool", ProviderExecuted: true, Result: json.RawMessage(`42`)},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: new(4)}}},
	)
	var events []error
	result := StreamText(t.Context(), m, WithModelMessages(provider.UserText("hi")), WithTools(ToolSet{"tool": {
		ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) { return nil, convertErr },
	}}))
	for event := range result.FullStream() {
		if e, ok := event.(StreamError); ok {
			events = append(events, e.Error)
		}
	}
	require.Len(t, events, 2)
	assert.Same(t, fatal, events[0])
	assert.ErrorIs(t, events[1], convertErr)
	assert.Same(t, fatal, result.Err())
	require.Len(t, result.Steps(), 1)
	assert.Equal(t, new(4), result.Usage().InputTokens.Total)
}

func TestStreamError_UnrecoveredFinishPrecedesLaterFileFailure(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "confirmed stream failure"})
	for _, tc := range []struct {
		name             string
		filter           bool
		recoveringFinish bool
	}{
		{name: "without transform"},
		{name: "with filtered file error", filter: true},
		{name: "cleanup stop does not recover after part failure", recoveringFinish: true},
		{name: "cleanup stop does not recover after filtered part failure", filter: true, recoveringFinish: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			finish := provider.FinishReason{Unified: provider.FinishReasonError, Raw: "error"}
			parts := []provider.StreamPart{
				{Type: provider.PartTextStart, ID: "text"},
				{Type: provider.PartTextDelta, ID: "text", Delta: "partial"},
				{Type: provider.PartTextEnd, ID: "text"},
				{Type: provider.PartError, APICallError: failure},
				{Type: provider.PartFinish, FinishReason: &finish, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: new(5)}}},
				{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeURL}},
			}
			wantFinish := finish
			if tc.recoveringFinish {
				wantFinish = provider.FinishReason{Unified: provider.FinishReasonStop}
				parts = append(parts,
					provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "lookup", Input: `{}`},
					provider.StreamPart{Type: provider.PartFinish, FinishReason: &wantFinish},
				)
			}
			model := streamErrorModel(parts...)
			var events, callbacks []error
			var executions int
			opts := []StreamOption{WithModelMessages(provider.UserText("hi")), OnError(func(err error) { callbacks = append(callbacks, err) }),
				WithStopWhen(StepCountIs(2)), WithTools(ToolSet{"lookup": {
					Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						executions++
						return json.RawMessage(`null`), nil
					},
				}}),
			}
			if tc.filter {
				opts = append(opts, WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if e, ok := part.(StreamError); !ok || e.Error == failure {
							emit(part)
						}
						return nil
					}}
				}))
			}
			result := StreamText(t.Context(), model, opts...)
			for part := range result.FullStream() {
				if e, ok := part.(StreamError); ok {
					events = append(events, e.Error)
				}
			}
			assert.Same(t, failure, result.Err())
			assert.Zero(t, executions)
			assert.Equal(t, 1, model.callCount)
			assert.Equal(t, events, callbacks)
			if tc.filter {
				require.Len(t, events, 1)
			} else {
				require.Len(t, events, 2)
				assert.ErrorContains(t, events[1], "invalid generated file data")
			}
			assert.Same(t, failure, events[0])
			require.Len(t, result.Steps(), 1)
			assert.Equal(t, wantFinish, result.FinishReason())
			assert.Equal(t, new(5), result.Usage().InputTokens.Total)
			assert.Equal(t, "partial", result.Text())
			assert.Empty(t, result.Files())
		})
	}
}

func TestStreamError_UnrecoveredFinishFailurePrecedence(t *testing.T) {
	pending := provider.NewAPICallError(provider.APICallErrorOptions{Message: "pending provider error"})
	fatal := provider.NewAPICallError(provider.APICallErrorOptions{Message: "fatal provider error"})
	pendingEvent := provider.StreamPart{Type: provider.PartError, APICallError: pending}
	failedFinish := provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonError}}
	nativeFinish := provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonLength}, Disposition: provider.StreamNativeFailedFinish}
	invalidFile := provider.StreamPart{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeURL}}
	fatalEvent := provider.StreamPart{Type: provider.PartError, APICallError: fatal, Disposition: provider.StreamFatalFailure}
	for _, tc := range []struct {
		name       string
		parts      []provider.StreamPart
		want       error
		wantEvents int
	}{
		{name: "processing error locks pending failure before a later fatal error", parts: []provider.StreamPart{pendingEvent, failedFinish, invalidFile, fatalEvent}, want: pending, wantEvents: 3},
		{name: "fatal error wins if pending failure was not locked", parts: []provider.StreamPart{pendingEvent, failedFinish, fatalEvent}, want: fatal, wantEvents: 2},
		{name: "fatal error wins over an earlier native failed finish", parts: []provider.StreamPart{pendingEvent, nativeFinish, fatalEvent}, want: fatal, wantEvents: 2},
		{name: "processing error with nothing pending fails immediately", parts: []provider.StreamPart{invalidFile, fatalEvent}, wantEvents: 1},
		{name: "processing error before any finish fails immediately despite pending error", parts: []provider.StreamPart{pendingEvent, invalidFile, fatalEvent}, wantEvents: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := streamErrorModel(tc.parts...)
			var observed []error
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
				OnError(func(err error) { observed = append(observed, err) }))
			for range result.FullStream() {
			}
			assert.Equal(t, 1, model.callCount)
			assert.Len(t, observed, tc.wantEvents)
			if tc.want != nil {
				assert.Same(t, tc.want, result.Err())
			} else {
				assert.ErrorContains(t, result.Err(), "invalid generated file data")
			}
		})
	}
}

func TestStreamError_CancelDuringPartConversionDoesNotReportAnotherError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fatal := provider.NewAPICallError(provider.APICallErrorOptions{Message: "fatal stream failure"})
	m := streamErrorModel(
		provider.StreamPart{Type: provider.PartError, Disposition: provider.StreamFatalFailure, APICallError: fatal},
		provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "call", ToolName: "tool", ProviderExecuted: true, Result: json.RawMessage(`42`)},
	)
	var events, callbacks []error
	var aborted bool
	result := StreamText(ctx, m, WithModelMessages(provider.UserText("hi")), WithTools(ToolSet{"tool": {
		ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) {
			cancel()
			return nil, ctx.Err()
		},
	}}), OnError(func(err error) { callbacks = append(callbacks, err) }))
	for part := range result.FullStream() {
		switch p := part.(type) {
		case StreamError:
			events = append(events, p.Error)
		case StreamAbort:
			aborted = true
		}
	}
	assert.Equal(t, []error{fatal}, events)
	assert.Equal(t, []error{fatal}, callbacks)
	assert.True(t, aborted)
	assert.NoError(t, result.Err())
	assert.ErrorIs(t, result.abortError(), context.Canceled)
}

func TestStreamError_RecoveredStepValidatesToolChoice(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered event"})
	m := streamErrorModel(
		provider.StreamPart{Type: provider.PartError, APICallError: failure},
		provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	)
	result := StreamText(t.Context(), m, WithModelMessages(provider.UserText("hi")), WithTools(ToolSet{"tool": {Description: "tool"}}), WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceRequired}))
	for range result.FullStream() {
	}
	assert.ErrorContains(t, result.Err(), "tool choice required")
	assert.Equal(t, provider.FinishReasonError, result.FinishReason().Unified)
	assert.Equal(t, 1, m.callCount)
}
