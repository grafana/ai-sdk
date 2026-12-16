package openai

import (
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoStream_FinishOnClose(t *testing.T) {
	text := []string{
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Partial answer"}`,
	}
	reasoning := []string{
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"Considering"}`,
	}
	tool := []string{
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"city\":\"Paris\"}"}`,
	}
	const created = `{"type":"response.created","response":{"id":"resp_1","model":"gpt-4o","created_at":1,"status":"in_progress"}}`
	const toolDone = `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather","status":"completed","arguments":"{\"city\":\"Paris\"}"}}`
	for _, tc := range []struct {
		name     string
		output   []string
		terminal string
		want     provider.FinishReason
		parts    []provider.StreamPartType
		delta    string
	}{
		{name: "no output", want: provider.FinishReason{Unified: provider.FinishReasonInterrupted}},
		{name: "partial text", output: text, want: provider.FinishReason{Unified: provider.FinishReasonInterrupted}, parts: []provider.StreamPartType{provider.PartTextStart, provider.PartTextDelta}, delta: "Partial answer"},
		{name: "partial reasoning", output: reasoning, want: provider.FinishReason{Unified: provider.FinishReasonInterrupted}, parts: []provider.StreamPartType{provider.PartReasoningStart, provider.PartReasoningDelta}, delta: "Considering"},
		{name: "open tool input", output: tool, want: provider.FinishReason{Unified: provider.FinishReasonInterrupted}, parts: []provider.StreamPartType{provider.PartToolInputStart, provider.PartToolInputDelta}, delta: `{"city":"Paris"}`},
		{name: "completed tool call", output: tool, terminal: toolDone, want: provider.FinishReason{Unified: provider.FinishReasonInterrupted}, parts: []provider.StreamPartType{provider.PartToolInputStart, provider.PartToolInputDelta, provider.PartToolInputEnd, provider.PartToolCall}, delta: `{"city":"Paris"}`},
		{name: "error then EOF", output: text, terminal: `{"type":"error","sequence_number":4,"code":"server_error","message":"Stream failed","param":null}`, want: provider.FinishReason{Unified: provider.FinishReasonError, Raw: "error"}, parts: []provider.StreamPartType{provider.PartTextStart, provider.PartTextDelta, provider.PartError}, delta: "Partial answer"},
		{name: "completed", output: text, terminal: `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":3,"output_tokens":2}}}`, want: provider.FinishReason{Unified: provider.FinishReasonStop}, parts: []provider.StreamPartType{provider.PartTextStart, provider.PartTextDelta}, delta: "Partial answer"},
		{name: "incomplete max tokens", output: text, terminal: `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`, want: provider.FinishReason{Unified: provider.FinishReasonLength, Raw: "max_output_tokens"}, parts: []provider.StreamPartType{provider.PartTextStart, provider.PartTextDelta}, delta: "Partial answer"},
		{name: "incomplete unknown reason", output: text, terminal: `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"unknown_reason"}}}`, want: provider.FinishReason{Unified: provider.FinishReasonOther, Raw: "unknown_reason"}, parts: []provider.StreamPartType{provider.PartTextStart, provider.PartTextDelta}, delta: "Partial answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := append([]string{created}, tc.output...)
			if tc.terminal != "" {
				events = append(events, tc.terminal)
			}
			parts := collectHTTPStream(t, events, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
			types := make([]provider.StreamPartType, 0, len(parts))
			var delta string
			for _, part := range parts {
				types = append(types, part.Type)
				delta += part.Delta
				if part.Type == provider.PartToolCall {
					assert.Equal(t, "call_1", part.ToolCallID)
					assert.JSONEq(t, `{"city":"Paris"}`, part.Input)
				}
			}
			want := append([]provider.StreamPartType{provider.PartStreamStart, provider.PartResponseMeta}, tc.parts...)
			require.Equal(t, append(want, provider.PartFinish), types)
			assert.Equal(t, tc.delta, delta)
			finish := parts[len(parts)-1]
			require.NotNil(t, finish.FinishReason)
			assert.Equal(t, tc.want, *finish.FinishReason)
			require.NotNil(t, finish.Usage)
			if tc.want.Unified == provider.FinishReasonStop {
				assert.Equal(t, new(3), finish.Usage.InputTokens.Total)
			} else {
				assert.Equal(t, &provider.Usage{}, finish.Usage)
			}
			assert.JSONEq(t, `{"responseId":"resp_1"}`, string(finish.ProviderMetadata["openai"]))
		})
	}
}
