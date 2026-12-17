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

func TestHandler_ExpectedFailureSDKAssistantHistory1330(t *testing.T) {
	runtime, err := execution.New(execution.Config{
		Selector: func(context.Context, string, provider.CallOptions, json.RawMessage) (execution.Selection, error) {
			assert.Fail(t, "#1330 reached model selection; replace the expected failure with a success case")
			return execution.Selection{}, errRequest
		},
		Limits: execution.DefaultLimits,
	})
	require.NoError(t, err)
	h, err := New(runtime)
	require.NoError(t, err)

	const tool = `"tool_calls":[{"id":"call_fixture","type":"function","function":{"name":"lookup_color","arguments":"{\"item\":\"paper kite\"}"}}]`
	for _, tc := range []struct{ name, assistant string }{
		{"verbatim node 7.65.0", `{"role":"assistant","content":null,"refusal":null,` + tool + `,"parsed":null}`},
		{"annotations only", `{"role":"assistant","content":null,` + tool + `,"annotations":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"alias","messages":[{"role":"user","content":"Use the tool"},` + tc.assistant + `,{"role":"tool","tool_call_id":"call_fixture","content":"blue"}]}`
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code, "expected failure #1330")
			assert.JSONEq(t, `{"error":{"message":"invalid or unsupported request","type":"invalid_request_error","param":null,"code":"invalid_request"}}`, w.Body.String())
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
