package chatcompletions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_RejectsUnsupportedRequestBeforeSelection(t *testing.T) {
	runtime, err := execution.New(execution.Config{
		Selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (execution.Selection, error) {
			t.Error("invalid request reached model selection")
			return execution.Selection{}, errRequest
		},
		Limits: execution.DefaultLimits,
	})
	require.NoError(t, err)
	h, err := New(runtime)
	require.NoError(t, err)

	with := func(fields string) string { return strings.TrimSuffix(basic, "}") + "," + fields + "}" }
	withContent := func(content string) string { return strings.Replace(basic, `"hello"`, content, 1) }
	const textPart = `{"type":"text","text":"hello"}`
	for _, tc := range []struct{ name, body string }{
		{"unsupported top-level field", with(`"audio":{}`)},
		{"unsupported text part property", withContent(`[{"type":"text","text":"hello","cache_control":{"type":"ephemeral"}}]`)},
		{"unsupported content type", withContent(`[{"type":"image_url","text":"hello"}]`)},
		{"text part count", withContent(`[` + strings.Repeat(textPart+`,`, 1024) + textPart + `]`)},
		{"unsupported named choice field", with(`"tools":[{"type":"function","function":{"name":"run"}}],"tool_choice":{"type":"function","function":{"name":"run","description":"ignored"}}`)},
		{"storage", with(`"store":true`)},
		{"multiple choices", with(`"n":2`)},
		{"unsupported reasoning effort", with(`"reasoning_effort":"max"`)},
		{"temperature range", with(`"temperature":3`)},
		{"output token bound", with(`"max_completion_tokens":2147483648`)},
		{"empty stop list", with(`"stop":[]`)},
		{"malformed stop list", with(`"stop":[null]`)},
		{"missing model", `{"messages":[{"role":"user","content":"hello"}]}`},
		{"message count", `{"model":"alias","messages":[` + strings.Repeat(`{"role":"user","content":"x"},`, 1024) + `{"role":"user","content":"x"}]}`},
		{"unknown tool choice", with(`"tool_choice":"custom"`)},
		{"unsupported tool type", with(`"tools":[{"type":"custom","function":{"name":"run"}}]`)},
		{"unsupported historical call type", `{"model":"alias","messages":[{"role":"assistant","tool_calls":[{"id":"call","type":"custom","function":{"name":"run","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call","content":"ok"}]}`},
		{"orphan tool result", `{"model":"alias","messages":[{"role":"tool","tool_call_id":"missing","content":"ok"}]}`},
		{"historical call count", chatWithToolHistory(129)},
		{"tool message non-text part", `{"model":"alias","messages":[{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"run","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call","content":[{"type":"image_url","text":"ok"}]}]}`},
		{"tool message unsupported text part property", `{"model":"alias","messages":[{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"run","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call","content":[{"type":"text","text":"ok","cache_control":{"type":"ephemeral"}}]}]}`},
		{"tool message text part missing text", `{"model":"alias","messages":[{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"run","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call","content":[{"type":"text"}]}]}`},
		{"tool message text part count", `{"model":"alias","messages":[{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"run","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call","content":[` + strings.Repeat(textPart+`,`, 1024) + textPart + `]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.JSONEq(t, `{"error":{"message":"invalid or unsupported request","type":"invalid_request_error","param":null,"code":"invalid_request"}}`, w.Body.String())
		})
	}
}

func TestHandler_AcceptsToolMessageTextPartArray(t *testing.T) {
	for _, tc := range []struct {
		name     string
		content  string
		expected string
	}{
		{
			name:     "multiple text parts preserve order",
			content:  `[{"type":"text","text":"part 1"},{"type":"text","text":" part 2"}]`,
			expected: "part 1 part 2",
		},
		{
			name:     "empty text part array",
			content:  `[]`,
			expected: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var captured provider.CallOptions
			h := testHandler(t, &fakeModel{generate: func(_ context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
				captured = opts
				return textResult(), nil
			}})
			body := `{"model":"alias","messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":` + tc.content + `}]}`
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			require.Len(t, captured.Prompt, 3)
			toolMsg := captured.Prompt[2]
			assert.Equal(t, provider.RoleTool, toolMsg.Role)
			require.Len(t, toolMsg.Content, 1)
			part := toolMsg.Content[0]
			assert.Equal(t, provider.ContentPartTypeToolResult, part.Type)
			assert.Equal(t, "call_1", part.ToolCallID)
			assert.Equal(t, "lookup", part.ToolName)
			require.NotNil(t, part.Output)
			assert.Equal(t, provider.ToolOutputText, part.Output.Type)
			assert.Equal(t, tc.expected, part.Output.Text)
		})
	}
}

func chatWithToolHistory(count int) string {
	calls := make([]string, count)
	results := make([]string, count)
	for i := range count {
		calls[i] = fmt.Sprintf(`{"id":"call%d","type":"function","function":{"name":"run","arguments":"{}"}}`, i)
		results[i] = fmt.Sprintf(`{"role":"tool","tool_call_id":"call%d","content":"ok"}`, i)
	}
	return `{"model":"alias","messages":[{"role":"assistant","tool_calls":[` + strings.Join(calls, ",") + `]},` + strings.Join(results, ",") + `]}`
}
