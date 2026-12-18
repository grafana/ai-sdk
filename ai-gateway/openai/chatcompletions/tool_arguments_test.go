package chatcompletions

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_CompatibleToolArguments(t *testing.T) {
	for _, tc := range []struct {
		name, args, finish string
		stream, strict     bool
		wantArgs           string
		wantError          bool
	}{
		{name: "unary empty", finish: "tool_calls", wantArgs: "{}"},
		{name: "unary blank", args: " \t", finish: "tool_calls", wantArgs: "{}"},
		{name: "unary padded", args: ` {"city":"Oslo"} `, finish: "tool_calls", wantArgs: ` {"city":"Oslo"} `},
		{name: "unary partial", args: " \t", finish: "length", wantArgs: " \t"},
		{name: "unary malformed", args: "not-json", finish: "tool_calls", wantError: true},
		{name: "unary strict empty", finish: "tool_calls", strict: true, wantError: true},
		{name: "stream empty", finish: "tool_calls", stream: true, wantArgs: "{}"},
		{name: "stream blank", args: " \t", finish: "tool_calls", stream: true, wantError: true},
		{name: "stream strict empty", finish: "tool_calls", stream: true, strict: true, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := json.Marshal(tc.args)
			require.NoError(t, err)
			call := fmt.Sprintf(`"id":"call","type":"function","function":{"name":"weather","arguments":%s}`, args)
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,%s}]}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", call, tc.finish)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{%s}]},"finish_reason":%q}]}`, call, tc.finish)
			}))
			t.Cleanup(backend.Close)
			model := openaicompatible.New("test", openaicompatible.WithBaseURL(backend.URL))
			h := testHandlerWithTarget(t, model, execution.TargetOpenAICompatible)
			tool := `"name":"weather","parameters":{"type":"object"}`
			if tc.strict {
				tool = `"name":"weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`
			}
			body := fmt.Sprintf(`%s,"stream":%t,"tools":[{"type":"function","function":{%s}}]}`, strings.TrimSuffix(basic, "}"), tc.stream, tool)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if !tc.stream {
				if tc.wantError {
					assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
					return
				}
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var result completion
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Len(t, result.Choices, 1)
				require.Len(t, result.Choices[0].Message.ToolCalls, 1)
				assert.Equal(t, tc.wantArgs, result.Choices[0].Message.ToolCalls[0].Function.Arguments)
				assert.Equal(t, tc.finish, result.Choices[0].Finish)
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			if tc.wantError {
				assert.Contains(t, w.Body.String(), `"error":`)
				assert.NotContains(t, w.Body.String(), "[DONE]")
				assert.NotContains(t, w.Body.String(), `"finish_reason":"tool_calls"`)
				return
			}
			var deltas, finishes []string
			frames := strings.Split(strings.TrimSpace(w.Body.String()), "\n\n")
			require.Equal(t, "data: [DONE]", frames[len(frames)-1])
			for _, frame := range frames[:len(frames)-1] {
				var event chunk
				require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frame, "data: ")), &event))
				require.Len(t, event.Choices, 1)
				if finish := event.Choices[0].Finish; finish != nil {
					finishes = append(finishes, *finish)
				}
				for _, delta := range event.Choices[0].Delta.ToolCalls {
					require.NotNil(t, delta.Function.Arguments)
					deltas = append(deltas, *delta.Function.Arguments)
				}
			}
			assert.Equal(t, []string{"", tc.wantArgs}, deltas)
			assert.Equal(t, []string{tc.finish}, finishes)
		})
	}
}

func TestMapGenerate_AbsentToolArguments(t *testing.T) {
	r := requestWith(t, `,"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}]`)
	result := &provider.GenerateResult{
		Content:      []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "call", ToolName: "weather"}},
		FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
	}
	_, err := mapGenerate(result, r, "id", "model", 1)
	require.ErrorIs(t, err, errOutput)
}
