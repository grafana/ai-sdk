package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/provider"
)

func TestToUIMessageStream_ToolErrorWarning(t *testing.T) {
	failure := errors.New("private model error")
	call := StreamToolCall{ToolCallID: "call-1", ToolName: "test-tool"}
	toolError := StreamToolError{ToolCallID: "call-1", ToolName: "test-tool", Error: failure}
	reasoning := StreamReasoningStart{ID: "r1"}
	start := StreamStartStep{}
	finish := StreamFinishStep{}
	later := []TextStreamPart{start, call, toolError, finish, start, reasoning, finish}
	redact := WithUIMessageStreamRedactToolErrors(true)
	for _, tc := range []struct {
		name   string
		parts  []TextStreamPart
		opts   []UIMessageStreamOption
		wantID string
	}{
		{name: "masked error then later reasoning", parts: later, opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "once per stream", parts: append(append([]TextStreamPart{}, later...), start, StreamToolError{ToolCallID: "call-2", Error: failure}, finish, start, reasoning), opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "first mismatched call", parts: []TextStreamPart{start, toolError, StreamToolError{ToolCallID: "call-2", Error: failure}, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "persists across empty steps", parts: []TextStreamPart{start, toolError, finish, start, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "default preserves model error", parts: later},
		{name: "redaction disabled", parts: later, opts: []UIMessageStreamOption{OnUIMessageStreamError(func(error) string { return "private callback text" }), WithUIMessageStreamRedactToolErrors(false)}},
		{name: "callback implies redaction", parts: later, opts: []UIMessageStreamOption{OnUIMessageStreamError(func(error) string { return "private callback text" })}, wantID: "call-1"},
		{name: "callback preserves model text", parts: later, opts: []UIMessageStreamOption{OnUIMessageStreamError(func(err error) string { return err.Error() })}},
		{name: "masked text matches", parts: []TextStreamPart{start, StreamToolError{ToolCallID: "call-1", Error: errors.New("An error occurred.")}, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}},
		{name: "reasoning suppressed", parts: later, opts: []UIMessageStreamOption{redact, WithUIMessageStreamReasoning(false)}},
		{name: "same step reasoning", parts: []TextStreamPart{start, call, toolError, reasoning, finish}, opts: []UIMessageStreamOption{redact}},
		{name: "earlier reasoning", parts: []TextStreamPart{start, reasoning, call, toolError, finish, start, StreamTextStart{ID: "t1"}}, opts: []UIMessageStreamOption{redact}},
		{name: "pre-step approved execution", parts: []TextStreamPart{toolError, start, reasoning}, opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "invalid call", parts: []TextStreamPart{start, StreamToolCall{ToolCallID: "call-1", ToolName: "test-tool", Invalid: true, Error: failure}, toolError, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}, wantID: "call-1"},
		{name: "provider execution", parts: []TextStreamPart{start, StreamToolError{ToolCallID: "call-1", Error: failure, ProviderExecuted: true}, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}},
		{name: "provider invalid call", parts: []TextStreamPart{start, StreamToolCall{ToolCallID: "call-1", Invalid: true, Error: failure, ProviderExecuted: true}, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}},
		{name: "nil application error", parts: []TextStreamPart{start, StreamToolError{ToolCallID: "call-1"}, finish, start, reasoning}, opts: []UIMessageStreamOption{redact}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(opts ...UIMessageStreamOption) []UIMessageChunk {
				parts := make(chan TextStreamPart, len(tc.parts))
				for _, part := range tc.parts {
					parts <- part
				}
				close(parts)
				result := &StreamTextResult{fullStream: parts}
				return collectUIChunks(result.ToUIMessageStream(opts...))
			}
			baseline := run(tc.opts...)
			var warnings []provider.Warning
			opts := append(append([]UIMessageStreamOption{}, tc.opts...), OnUIMessageStreamWarning(func(w provider.Warning) { warnings = append(warnings, w) }))
			got := run(opts...)
			assert.Equal(t, baseline, got, "warning reporting must leave chunks unchanged")
			if tc.wantID == "" {
				assert.Empty(t, warnings)
				return
			}
			require.Len(t, warnings, 1)
			assert.Equal(t, provider.WarnOther, warnings[0].Type)
			assert.Contains(t, warnings[0].Message, `tool call "`+tc.wantID+`"`)
			assert.Contains(t, warnings[0].Message, "reasoning from a later step")
			assert.Contains(t, warnings[0].Message, "https://ai-sdk.dev/docs/ai-sdk-ui/chatbot-tool-usage#tool-error-text-and-message-history")
			assert.NotContains(t, warnings[0].Message, failure.Error())
			assert.NotContains(t, warnings[0].Message, "private callback text")
		})
	}
}

func TestToUIMessageStream_ToolErrorWarningCallbackOrder(t *testing.T) {
	parts := make(chan TextStreamPart, 4)
	parts <- StreamToolCall{ToolCallID: "call-1", Invalid: true, Error: errors.New("private")}
	parts <- StreamToolError{ToolCallID: "call-1", Error: errors.New("private")}
	parts <- StreamStartStep{}
	parts <- StreamReasoningStart{ID: "r1"}
	close(parts)
	result := &StreamTextResult{fullStream: parts}
	calls := 0
	entered := make(chan provider.Warning, 1)
	release := make(chan struct{})
	stream := result.ToUIMessageStream(
		OnUIMessageStreamError(func(error) string { calls++; return "redacted" }),
		OnUIMessageStreamWarning(func(w provider.Warning) { entered <- w; <-release }),
	)
	assert.Equal(t, ChunkToolInputError, (<-stream).Type)
	assert.Equal(t, ChunkStartStep, (<-stream).Type)
	select {
	case w := <-entered:
		assert.Contains(t, w.Message, `"call-1"`)
		select {
		case chunk := <-stream:
			t.Errorf("chunk forwarded before callback returned: %#v", chunk)
		default:
		}
	case chunk := <-stream:
		t.Errorf("reasoning forwarded without warning: %#v", chunk)
	}
	close(release)
	for range stream {
	}
	assert.Equal(t, 1, calls, "invalid call error converter must run only once")
}

func TestToUIMessageStream_ToolErrorWarningModelHistory(t *testing.T) {
	for _, toolName := range []string{"weather", "missing"} {
		t.Run(toolName, func(t *testing.T) {
			calls := 0
			var modelErrorText string
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				calls++
				if calls == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts(toolName, `{}`)}, nil
				}
				for _, output := range promptToolOutputs(opts.Prompt) {
					modelErrorText = output.Text
				}
				parts := make(chan provider.StreamPart, 4)
				parts <- provider.StreamPart{Type: provider.PartReasoningStart, ID: "r1"}
				parts <- provider.StreamPart{Type: provider.PartReasoningDelta, ID: "r1", Delta: "thinking"}
				parts <- provider.StreamPart{Type: provider.PartReasoningEnd, ID: "r1"}
				parts <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
				close(parts)
				return &provider.StreamResult{Stream: parts}, nil
			}}
			result := StreamText(t.Context(), model,
				WithModelMessages(provider.UserText("weather")),
				WithTools(ToolSet{"weather": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					return nil, errors.New("private backend timeout")
				}}}),
				WithStopWhen(StepCountIs(2)),
			)
			var warnings []provider.Warning
			chunks := collectUIChunks(result.ToUIMessageStream(
				OnUIMessageStreamError(func(error) string { return "redacted" }),
				OnUIMessageStreamWarning(func(w provider.Warning) { warnings = append(warnings, w) }),
			))
			require.NoError(t, result.Err())
			require.Len(t, warnings, 1)
			require.NotEmpty(t, modelErrorText)
			assert.NotEqual(t, "redacted", modelErrorText)
			assert.NotContains(t, warnings[0].Message, modelErrorText)
			assert.Empty(t, result.Warnings(), "UI warnings do not mutate generation warnings")
			var errors []UIMessageChunk
			for _, chunk := range chunks {
				if chunk.Type == ChunkToolInputError || chunk.Type == ChunkToolOutputError {
					errors = append(errors, chunk)
				}
			}
			require.Len(t, errors, 1)
			assert.Equal(t, "redacted", errors[0].ErrorText)
			assert.Contains(t, warnings[0].Message, errors[0].ToolCallID)
		})
	}
}
