package chatcompletions

import (
	"context"
	"encoding/json"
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
	for _, tc := range []struct{ name, body string }{
		{"unsupported top-level field", with(`"audio":{}`)},
		{"unsupported text part property", withContent(`[{"type":"text","text":"hello","cache_control":{"type":"ephemeral"}}]`)},
		{"unsupported image part", withContent(`[{"type":"image_url","image_url":{"url":"https://example.invalid/p.png"}}]`)},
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mapRequest([]byte(tc.body))
			require.ErrorIs(t, err, errRequest)
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.JSONEq(t, `{"error":{"message":"invalid or unsupported request","type":"invalid_request_error","param":null,"code":"invalid_request"}}`, w.Body.String())
		})
	}
}
