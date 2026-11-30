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

func TestMapRequest_LastDuplicateWins(t *testing.T) {
	const body = `{
		"model":{},"\u006dodel":"alias",
		"messages":false,"messages":[{"role":[],"role":"user","content":[{"type":"text","text":{},"text":"hello"}]}],
		"temperature":"invalid","temperature":null,
		"stop":[null],"stop":["done"],
		"tools":[{"type":"function","function":{"unsupported":true},"function":{"name":"run","parameters":{"properties":{"Key":{"const":9007199254740993},"key":{"const":1}}}}}],
		"tool_choice":{"type":"function","function":{"name":0,"name":"run"}},
		"response_format":{"type":"json_schema","json_schema":"invalid"},"response_format":{"type":"text"}
	}`
	r, err := mapRequest([]byte(body))
	require.NoError(t, err)
	assert.Equal(t, "alias", r.Model)
	require.Len(t, r.options.Prompt, 1)
	assert.Equal(t, []provider.ContentPart{provider.TextPart("hello")}, r.options.Prompt[0].Content)
	assert.Nil(t, r.options.Temperature)
	assert.Equal(t, []string{"done"}, r.options.StopSequences)
	assert.Equal(t, &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "run"}, r.options.ToolChoice)
	assert.Nil(t, r.options.ResponseFormat)
	require.Len(t, r.options.Tools, 1)
	assert.Equal(t, `{"properties":{"Key":{"const":9007199254740993},"key":{"const":1}}}`, string(r.options.Tools[0].InputSchema))
	require.NoError(t, r.toolValidators["run"].Validate(json.RawMessage(`{"Key":9007199254740993,"key":1}`)))
}

func TestMapRequest_ExistingEdgeValues(t *testing.T) {
	t.Run("nulls and empty content stay accepted", func(t *testing.T) {
		r := requestWith(t, `,"messages":[{"role":"user","content":[],"tool_calls":null,"tool_call_id":null}],"stop":null,"tools":null,"tool_choice":null,"response_format":null,"stream_options":null,"n":null,"store":null`)
		require.Len(t, r.options.Prompt, 1)
		assert.Empty(t, r.options.Prompt[0].Content)
		assert.Nil(t, r.options.StopSequences)
		assert.Nil(t, r.options.ToolChoice)
	})
	t.Run("inclusive typed and byte bounds", func(t *testing.T) {
		r := requestWith(t, `,"model":"`+strings.Repeat("é", 128)+`","temperature":2.0000000000000001,"top_p":0,"frequency_penalty":-2,"presence_penalty":2,"max_completion_tokens":2147483647,"stop":["a","b","c",""]`)
		assert.Len(t, r.Model, 256)
		assert.Equal(t, ptr(2.0), r.options.Temperature)
		assert.Equal(t, ptr(0.0), r.options.TopP)
		assert.Equal(t, ptr(-2.0), r.options.FrequencyPenalty)
		assert.Equal(t, ptr(2.0), r.options.PresencePenalty)
		assert.Equal(t, ptr(2147483647), r.options.MaxOutputTokens)
		assert.Equal(t, []string{"a", "b", "c", ""}, r.options.StopSequences)
	})
}

func TestHandler_RejectsInvalidChatBeforeSelection(t *testing.T) {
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

	with := func(extra string) string { return strings.TrimSuffix(basic, "}") + "," + extra + "}" }
	withContent := func(content string) string { return strings.Replace(basic, `"hello"`, content, 1) }
	arrayOf := func(item string, count int) string { return "[" + strings.Repeat(item+",", count-1) + item + "]" }
	tool := `{"type":"function","function":{"name":"run"}}`
	tools := make([]string, 129)
	for i := range tools {
		tools[i] = strings.Replace(tool, `"run"`, fmt.Sprintf(`"run%d"`, i), 1)
	}
	call := `{"id":"call","type":"function","function":{"name":"run","arguments":"{}"}}`
	withCall := func(call, next string) string {
		return with(`"messages":[{"role":"assistant","content":null,"tool_calls":[` + call + `]}` + next + `]`)
	}
	result := `,{"role":"tool","tool_call_id":"call","content":"ok"}`
	withID := func(id string) string {
		return withCall(strings.Replace(call, `"call"`, id, 1), strings.Replace(result, `"call"`, id, 1))
	}
	for _, tc := range []struct{ name, body string }{
		{"case variant alongside exact key", with(`"Model":"alias"`)},
		{"unknown nested field", with(`"tools":[{"type":"function","function":{"name":"run","extension":false}}]`)},
		{"case variant in text part", withContent(`[{"type":"text","text":"good","Text":"wrong case"}]`)},
		{"case variant in named choice", with(`"tools":[` + tool + `],"tool_choice":{"type":"function","function":{"name":"run","Name":"run"}}`)},
		{"last duplicate is invalid", with(`"model":null`)},
		{"trailing JSON document", basic + ` {}`},
		{"empty model", with(`"model":""`)},
		{"model byte bound", with(`"model":"` + strings.Repeat("é", 129) + `"`)},
		{"messages null", with(`"messages":null`)},
		{"empty message array", with(`"messages":[]`)},
		{"message count", with(`"messages":` + arrayOf(`{"role":"user","content":"x"}`, 1025))},
		{"content part count", withContent(arrayOf(`{"type":"text","text":"x"}`, 1025))},
		{"null text field", withContent(`[{"type":"text","text":null}]`)},
		{"null user content", withContent(`null`)},
		{"null parameters", with(`"tools":[{"type":"function","function":{"name":"run","parameters":null}}]`)},
		{"boolean parameters", with(`"tools":[{"type":"function","function":{"name":"run","parameters":true}}]`)},
		{"boolean response schema", with(`"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":true}}`)},
		{"unsupported tool type", with(`"tools":[` + strings.Replace(tool, `"type":"function"`, `"type":"custom"`, 1) + `]`)},
		{"invalid function name", with(`"tools":[` + strings.Replace(tool, `"run"`, `"run\n"`, 1) + `]`)},
		{"missing format schema", with(`"response_format":{"type":"json_schema","json_schema":null}`)},
		{"unexpected format schema", with(`"response_format":{"type":"text","json_schema":{"name":"x","schema":{}}}`)},
		{"nonstream usage", with(`"stream":null,"stream_options":{"include_usage":false}`)},
		{"empty stop list", with(`"stop":[]`)},
		{"stop count", with(`"stop":["a","b","c","d","e"]`)},
		{"token overflow", with(`"max_completion_tokens":2147483648`)},
		{"integer spelling", with(`"n":1.0`)},
		{"sampling above range", with(`"temperature":2.000000000000001`)},
		{"tool declaration count", with(`"tools":[` + strings.Join(tools, ",") + `]`)},
		{"repeated tool name", with(`"tools":[` + tool + `,` + tool + `]`)},
		{"undeclared named choice", with(`"tools":[` + tool + `],"tool_choice":{"type":"function","function":{"name":"other"}}`)},
		{"unresolved call", withCall(call, "")},
		{"mismatched result", withCall(call, strings.Replace(result, `"call"`, `"other"`, 1))},
		{"unsupported historical call type", withCall(strings.Replace(call, `"type":"function"`, `"type":"custom"`, 1), result)},
		{"nonobject arguments", withCall(strings.Replace(call, `"{}"`, `"[]"`, 1), result)},
		{"nonstring result", withCall(call, strings.Replace(result, `"ok"`, `[{"type":"text","text":"ok"}]`, 1))},
		{"empty call ID with matching result", withID(`""`)},
		{"call ID byte bound", withID(fmt.Sprintf("%q", strings.Repeat("é", 129)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mapRequest([]byte(tc.body))
			require.ErrorIs(t, err, errRequest)
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, `{"error":{"message":"invalid or unsupported request","type":"invalid_request_error","param":null,"code":"invalid_request"}}`, w.Body.String())
		})
	}
}
