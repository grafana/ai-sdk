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

func TestCloseUnresolvedToolCalls(t *testing.T) {
	const text = "did not run"
	call := func(id string) provider.ContentPart {
		return provider.ToolCallPart(id, "lookup", json.RawMessage(`{}`))
	}
	result := func(id, output string) provider.ContentPart {
		return provider.ToolResultPart(id, "lookup", &provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: output})
	}
	providerCall := call("p1")
	providerCall.ProviderExecuted = true
	approval := provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "a1", ToolCallID: "c1"}

	tests := []struct {
		name     string
		messages []provider.Message
		want     []provider.Message
	}{
		{
			name: "a call without a result joins the next tool message",
			messages: []provider.Message{
				provider.NewAssistantMessage(call("c1"), call("c2")),
				provider.NewToolMessage(result("c2", "invalid input")),
			},
			want: []provider.Message{
				provider.NewAssistantMessage(call("c1"), call("c2")),
				provider.NewToolMessage(result("c2", "invalid input"), result("c1", text)),
			},
		},
		{
			name: "a call without a tool message gets one after its assistant message",
			messages: []provider.Message{
				provider.NewAssistantMessage(call("c1")),
				provider.UserText("go on"),
			},
			want: []provider.Message{
				provider.NewAssistantMessage(call("c1")),
				provider.NewToolMessage(result("c1", text)),
				provider.UserText("go on"),
			},
		},
		{
			name: "a result after a user message does not resolve the call",
			messages: []provider.Message{
				provider.NewAssistantMessage(call("c1")),
				provider.UserText("go on"),
				provider.NewToolMessage(result("c1", "late")),
			},
			want: []provider.Message{
				provider.NewAssistantMessage(call("c1")),
				provider.NewToolMessage(result("c1", text)),
				provider.UserText("go on"),
				provider.NewToolMessage(result("c1", "late")),
			},
		},
		{
			name: "resolved, provider-executed and approval calls stay as they are",
			messages: []provider.Message{
				provider.NewAssistantMessage(call("c1"), approval, providerCall, call("c3")),
				provider.NewAssistantMessage(provider.TextPart("checking")),
				provider.NewToolMessage(result("c3", "ok")),
			},
			want: []provider.Message{
				provider.NewAssistantMessage(call("c1"), approval, providerCall, call("c3")),
				provider.NewAssistantMessage(provider.TextPart("checking")),
				provider.NewToolMessage(result("c3", "ok")),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneMessageContents(tc.messages)
			got := CloseUnresolvedToolCalls(tc.messages, text)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, before, tc.messages, "the input is not modified")
		})
	}
}

func TestCloseUnresolvedToolCalls_LetsAStepCutAtTheOutputLimitContinue(t *testing.T) {
	executed := 0
	tools := ToolSet{"lookup": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		executed++
		return json.RawMessage(`"found"`), nil
	}}}
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		ch := make(chan provider.StreamPart, 3)
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "c1", ToolName: "lookup", Input: `{"q":"a"}`}
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "c2", ToolName: "lookup", Input: `{"q":"b`}
		ch <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonLength}}
		close(ch)
		return &provider.StreamResult{Stream: ch}, nil
	}}
	history := []provider.Message{provider.UserText("look up a and b")}
	first := StreamText(t.Context(), model, WithModelMessages(history...), WithTools(tools))
	first.Wait()
	require.NoError(t, first.Err())
	assert.Zero(t, executed, "no tool runs when the step ends at the output limit")
	history = append(history, first.ResponseMessages()...)

	model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("retrying")}, nil
	}
	unclosed := StreamText(t.Context(), model, WithModelMessages(history...), WithTools(tools))
	unclosed.Wait()
	var missing *MissingToolResultsError
	require.True(t, errors.As(unclosed.Err(), &missing), "without the helper, the next call is refused: %v", unclosed.Err())
	assert.Equal(t, []string{"c1"}, missing.ToolCallIDs)

	var prompt []provider.Message
	model.streamFunc = func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		prompt = opts.Prompt
		return &provider.StreamResult{Stream: textStreamParts("retrying")}, nil
	}
	next := StreamText(t.Context(), model, WithModelMessages(CloseUnresolvedToolCalls(history, "did not run")...), WithTools(tools))
	assert.Equal(t, "retrying", next.Text())
	require.NoError(t, next.Err())
	var output *provider.ToolResultOutput
	for _, message := range prompt {
		for _, part := range message.Content {
			if part.Type == provider.ContentPartTypeToolResult && part.ToolCallID == "c1" {
				output = part.Output
			}
		}
	}
	require.NotNil(t, output, "the model sees the closed call")
	assert.Equal(t, provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: "did not run"}, *output)
}

func cloneMessageContents(messages []provider.Message) []provider.Message {
	clone := make([]provider.Message, len(messages))
	for i, message := range messages {
		clone[i] = message
		clone[i].Content = append([]provider.ContentPart(nil), message.Content...)
	}
	return clone
}
