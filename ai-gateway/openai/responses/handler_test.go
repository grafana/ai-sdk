package responses

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secret = "private-provider-secret"

type fakeModel struct {
	generate func(context.Context, provider.CallOptions) (*provider.GenerateResult, error)
	parts    []provider.StreamPart
}

func (*fakeModel) SpecificationVersion() string               { return "v4" }
func (*fakeModel) Provider() string                           { return "private-provider" }
func (*fakeModel) ModelID() string                            { return "private-model" }
func (*fakeModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (f *fakeModel) DoGenerate(ctx context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
	return f.generate(ctx, o)
}
func (f *fakeModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	ch := make(chan provider.StreamPart, len(f.parts))
	for _, p := range f.parts {
		ch <- p
	}
	close(ch)
	return &provider.StreamResult{Stream: ch}, nil
}

func serve(t *testing.T, f *fakeModel, raw string) *httptest.ResponseRecorder {
	t.Helper()
	return serveTarget(t, f, execution.Target{Type: execution.TargetOpenAI}, raw)
}

var testSealKey = []byte(strings.Repeat("k", MinSealKeyBytes))

func testSealer(t *testing.T) *sealer {
	t.Helper()
	sl, err := newSealer(testSealKey)
	require.NoError(t, err)
	return sl
}

func serveTarget(t *testing.T, f *fakeModel, target execution.Target, raw string, options ...Option) *httptest.ResponseRecorder {
	t.Helper()
	options = append([]Option{WithReasoningSealKey(testSealKey)}, options...)
	c, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: "canonical", Aliases: []string{"alias"}}, Model: execution.Translate(f, target)}})
	require.NoError(t, err)
	runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
	require.NoError(t, err)
	h, err := New(runtime, options...)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", Path, strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, req)
	return w
}

type sseEvent struct {
	name string
	data map[string]any
}

func events(t *testing.T, w *httptest.ResponseRecorder) []sseEvent {
	t.Helper()
	assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
	var out []sseEvent
	for _, frame := range strings.Split(strings.TrimSpace(w.Body.String()), "\n\n") {
		name, data, ok := strings.Cut(frame, "\ndata: ")
		require.True(t, ok, frame)
		var ev sseEvent
		ev.name = strings.TrimPrefix(name, "event: ")
		require.NoError(t, json.Unmarshal([]byte(data), &ev.data))
		require.Equal(t, ev.name, ev.data["type"])
		require.EqualValues(t, len(out), ev.data["sequence_number"])
		out = append(out, ev)
	}
	return out
}

func types(evs []sseEvent) []string {
	out := make([]string, len(evs))
	for i, ev := range evs {
		out[i] = ev.name
	}
	return out
}

func finishPart(reason provider.UnifiedFinishReason) provider.StreamPart {
	return provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: reason}, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: ptr(10), CacheRead: ptr(4)}, OutputTokens: provider.OutputTokenUsage{Total: ptr(7), Reasoning: ptr(3)}}}
}

func TestStream_EventOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string
		parts []provider.StreamPart
		want  []string
		check func(t *testing.T, terminal map[string]any)
	}{
		{"text", "", []provider.StreamPart{
			{Type: provider.PartStreamStart},
			{Type: provider.PartTextStart, ID: "t"},
			{Type: provider.PartTextDelta, ID: "t", Delta: "Hel"},
			{Type: provider.PartTextDelta, ID: "t", Delta: ""},
			{Type: provider.PartTextDelta, ID: "t", Delta: "lo"},
			{Type: provider.PartTextEnd, ID: "t"},
			finishPart(provider.FinishReasonStop),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done", "response.completed"}, func(t *testing.T, terminal map[string]any) {
			output := terminal["output"].([]any)
			require.Len(t, output, 1)
			assert.Equal(t, "Hello", output[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"])
			assert.JSONEq(t, `{"input_tokens":10,"input_tokens_details":{"cached_tokens":4,"cache_write_tokens":0},"output_tokens":7,"output_tokens_details":{"reasoning_tokens":3},"total_tokens":17}`, string(must(json.Marshal(terminal["usage"]))))
		}},
		{"function call", `,"tools":[` + weatherTool + `]`, []provider.StreamPart{
			{Type: provider.PartToolInputStart, ID: "call_1", ToolName: "weather"},
			{Type: provider.PartToolInputDelta, ID: "call_1", Delta: `{"city":`},
			{Type: provider.PartToolInputDelta, ID: "call_1", Delta: `"Rio"}`},
			{Type: provider.PartToolInputEnd, ID: "call_1"},
			{Type: provider.PartToolCall, ToolCallID: "call_1", ToolName: "weather", Input: `{"city":"Rio"}`},
			finishPart(provider.FinishReasonToolCalls),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.function_call_arguments.delta", "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.output_item.done", "response.completed"}, func(t *testing.T, terminal map[string]any) {
			item := terminal["output"].([]any)[0].(map[string]any)
			assert.Equal(t, "call_1", item["call_id"])
			assert.Equal(t, `{"city":"Rio"}`, item["arguments"])
		}},
		{"reasoning then text", "", []provider.StreamPart{
			{Type: provider.PartReasoningStart, ID: "r:0"},
			{Type: provider.PartReasoningDelta, ID: "r:0", Delta: "think"},
			{Type: provider.PartReasoningEnd, ID: "r:0"},
			{Type: provider.PartReasoningStart, ID: "r:1"},
			{Type: provider.PartReasoningEnd, ID: "r:1"},
			{Type: provider.PartTextStart, ID: "t"},
			{Type: provider.PartTextDelta, ID: "t", Delta: "done"},
			{Type: provider.PartTextEnd, ID: "t"},
			finishPart(provider.FinishReasonStop),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.reasoning_summary_part.added", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary_part.done", "response.output_item.done", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done", "response.completed"}, func(t *testing.T, terminal map[string]any) {
			reasoning := terminal["output"].([]any)[0].(map[string]any)
			assert.Equal(t, []any{map[string]any{"type": "summary_text", "text": "think"}}, reasoning["summary"])
			assert.NotContains(t, reasoning, "encrypted_content")
		}},
		{"tool call without input parts", `,"tools":[` + weatherTool + `]`, []provider.StreamPart{
			{Type: provider.PartToolCall, ToolCallID: "call_1", ToolName: "weather", Input: `{"city":"Rio"}`},
			finishPart(provider.FinishReasonToolCalls),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.output_item.done", "response.completed"}, func(t *testing.T, terminal map[string]any) {
			assert.Equal(t, `{"city":"Rio"}`, terminal["output"].([]any)[0].(map[string]any)["arguments"])
		}},
		{"two summary parts", "", []provider.StreamPart{
			{Type: provider.PartReasoningStart, ID: "r:0"},
			{Type: provider.PartReasoningDelta, ID: "r:0", Delta: "one"},
			{Type: provider.PartReasoningEnd, ID: "r:0"},
			{Type: provider.PartReasoningStart, ID: "r:1"},
			{Type: provider.PartReasoningDelta, ID: "r:1", Delta: "two"},
			{Type: provider.PartReasoningEnd, ID: "r:1"},
			finishPart(provider.FinishReasonStop),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.reasoning_summary_part.added", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary_part.done", "response.output_item.done", "response.completed"}, func(t *testing.T, terminal map[string]any) {
			assert.Equal(t, []any{map[string]any{"type": "summary_text", "text": "one"}, map[string]any{"type": "summary_text", "text": "two"}}, terminal["output"].([]any)[0].(map[string]any)["summary"])
		}},
		{"content filter finish", "", []provider.StreamPart{
			finishPart(provider.FinishReasonContentFilter),
		}, []string{"response.created", "response.in_progress", "response.incomplete"}, func(t *testing.T, terminal map[string]any) {
			assert.Equal(t, map[string]any{"reason": "content_filter"}, terminal["incomplete_details"])
		}},
		{"length finish", "", []provider.StreamPart{
			{Type: provider.PartTextStart, ID: "t"},
			{Type: provider.PartTextDelta, ID: "t", Delta: "cut"},
			{Type: provider.PartTextEnd, ID: "t"},
			finishPart(provider.FinishReasonLength),
		}, []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done", "response.incomplete"}, func(t *testing.T, terminal map[string]any) {
			assert.Equal(t, "incomplete", terminal["status"])
			assert.Equal(t, map[string]any{"reason": "max_output_tokens"}, terminal["incomplete_details"])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(t, &fakeModel{parts: tc.parts}, body(`,"stream":true`+tc.extra))
			require.Equal(t, 200, w.Code)
			evs := events(t, w)
			assert.Equal(t, tc.want, types(evs))
			tc.check(t, evs[len(evs)-1].data["response"].(map[string]any))
		})
	}
}

func TestStream_Failures(t *testing.T) {
	strictTool := `,"tools":[` + strings.Replace(weatherTool, `"type":"function",`, `"type":"function","strict":true,`, 1) + `]`
	twoCalls := []provider.StreamPart{
		{Type: provider.PartToolCall, ToolCallID: "a", ToolName: "weather", Input: `{"city":"A"}`},
		{Type: provider.PartToolCall, ToolCallID: "b", ToolName: "weather", Input: `{"city":"B"}`},
		finishPart(provider.FinishReasonToolCalls),
	}
	for _, tc := range []struct {
		name  string
		extra string
		parts []provider.StreamPart
		code  string
	}{
		{"provider error", "", []provider.StreamPart{{Type: provider.PartTextStart, ID: "t"}, {Type: provider.PartError, APICallError: &provider.APICallError{StatusCode: 429, Message: secret}}}, "rate_limit_exceeded"},
		{"in-band error", "", []provider.StreamPart{{Type: provider.PartError, APICallError: &provider.APICallError{Message: secret}}}, "upstream_error"},
		{"undeclared tool", "", []provider.StreamPart{{Type: provider.PartToolCall, ToolCallID: "c", ToolName: "other", Input: "{}"}, finishPart(provider.FinishReasonToolCalls)}, "upstream_error"},
		{"strict schema violation", strictTool, []provider.StreamPart{{Type: provider.PartToolCall, ToolCallID: "c", ToolName: "weather", Input: `{"city":1}`}, finishPart(provider.FinishReasonToolCalls)}, "upstream_error"},
		{"parallel calls refused", `,"parallel_tool_calls":false,"tools":[` + weatherTool + `]`, twoCalls, "upstream_error"},
		{"tool choice none", `,"tool_choice":"none","tools":[` + weatherTool + `]`, twoCalls, "upstream_error"},
		{"truncated tool call under length finish", `,"tools":[` + weatherTool + `]`, []provider.StreamPart{{Type: provider.PartToolCall, ToolCallID: "c", ToolName: "weather", Input: `{"city":"Ri`}, finishPart(provider.FinishReasonLength)}, "upstream_error"},
		{"no finish", "", []provider.StreamPart{{Type: provider.PartTextStart, ID: "t"}}, "upstream_error"},
		{"runtime lifecycle violation", "", []provider.StreamPart{{Type: provider.PartTextStart, ID: "t"}, finishPart(provider.FinishReasonStop)}, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(t, &fakeModel{parts: tc.parts}, body(`,"stream":true`+tc.extra))
			assert.NotContains(t, w.Body.String(), secret)
			evs := events(t, w)
			last := evs[len(evs)-1]
			require.Equal(t, "response.failed", last.name)
			response := last.data["response"].(map[string]any)
			assert.Equal(t, "failed", response["status"])
			assert.Equal(t, tc.code, response["error"].(map[string]any)["code"])
		})
	}
}

func TestStream_InterruptedFinish(t *testing.T) {
	for _, tc := range []struct {
		name      string
		closeText bool
		invalid   bool
		code      string
	}{
		{name: "open text", code: "upstream_error"},
		{name: "closed text", closeText: true, code: "upstream_error"},
		{name: "missing finish usage", invalid: true, code: "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.StreamPart{
				{Type: provider.PartTextStart, ID: "t"},
				{Type: provider.PartTextDelta, ID: "t", Delta: "partial-answer"},
			}
			if tc.closeText {
				parts = append(parts, provider.StreamPart{Type: provider.PartTextEnd, ID: "t"})
			}
			finish := finishPart(provider.FinishReasonInterrupted)
			if tc.invalid {
				finish.Usage = nil
			}
			parts = append(parts, finish)
			w := serve(t, &fakeModel{parts: parts}, body(`,"stream":true`))
			require.Equal(t, http.StatusOK, w.Code)
			evs := events(t, w)
			require.NotEmpty(t, evs)
			names := types(evs)
			assert.Contains(t, names, "response.output_text.delta")
			assert.NotContains(t, names, "response.completed")
			assert.NotContains(t, names, "response.incomplete")
			assert.Equal(t, tc.closeText, slices.Contains(names, "response.output_item.done"))
			last := evs[len(evs)-1]
			require.Equal(t, "response.failed", last.name)
			response := last.data["response"].(map[string]any)
			assert.Equal(t, tc.code, response["error"].(map[string]any)["code"])
			item := response["output"].([]any)[0].(map[string]any)
			assert.Equal(t, "partial-answer", item["content"].([]any)[0].(map[string]any)["text"])
		})
	}
}

func TestStream_FailureAfterFinish(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string
		parts []provider.StreamPart
	}{
		{"error after length finish", "", []provider.StreamPart{
			{Type: provider.PartTextStart, ID: "t"},
			{Type: provider.PartTextDelta, ID: "t", Delta: "cut"},
			{Type: provider.PartTextEnd, ID: "t"},
			finishPart(provider.FinishReasonLength),
			{Type: provider.PartError, APICallError: &provider.APICallError{Message: secret}},
		}},
		{"finish refused after reasoning", `,"tool_choice":"required","tools":[` + weatherTool + `]`, []provider.StreamPart{
			{Type: provider.PartReasoningStart, ID: "r"},
			{Type: provider.PartReasoningDelta, ID: "r", Delta: "think"},
			{Type: provider.PartReasoningEnd, ID: "r"},
			finishPart(provider.FinishReasonStop),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(t, &fakeModel{parts: tc.parts}, body(`,"stream":true`+tc.extra))
			assert.NotContains(t, w.Body.String(), secret)
			evs := events(t, w)
			names := types(evs)
			assert.NotContains(t, names, "response.incomplete")
			assert.NotContains(t, names, "response.completed")
			added, done := 0, 0
			for _, name := range names {
				switch name {
				case "response.output_item.added":
					added++
				case "response.output_item.done":
					done++
				}
			}
			assert.Equal(t, added, done, "every added item is done")
			last := evs[len(evs)-1]
			require.Equal(t, "response.failed", last.name)
			assert.Nil(t, last.data["response"].(map[string]any)["incomplete_details"])
		})
	}
}

func TestUnary(t *testing.T) {
	result := &provider.GenerateResult{
		Content: []provider.GenerateContentPart{
			{Type: provider.ContentReasoning, Text: "think"},
			{Type: provider.ContentText, Text: "Let me "},
			{Type: provider.ContentText, Text: "check."},
			{Type: provider.ContentToolCall, ToolCallID: "call_1", ToolName: "weather", Input: json.RawMessage(`{"city":"Rio"}`)},
		},
		FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
		Usage:        provider.Usage{InputTokens: provider.InputTokenUsage{Total: ptr(3), CacheWrite: ptr(1)}, OutputTokens: provider.OutputTokenUsage{Total: ptr(2)}},
	}
	w := serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return result, nil }}, body(`,"tools":[`+weatherTool+`]`))
	require.Equal(t, 200, w.Code, w.Body.String())
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "completed", got["status"])
	output := got["output"].([]any)
	require.Len(t, output, 4)
	assert.Equal(t, "reasoning", output[0].(map[string]any)["type"])
	assert.Equal(t, "Let me ", output[1].(map[string]any)["content"].([]any)[0].(map[string]any)["text"])
	assert.Equal(t, "check.", output[2].(map[string]any)["content"].([]any)[0].(map[string]any)["text"])
	call := output[3].(map[string]any)
	assert.Equal(t, "function_call", call["type"])
	assert.Equal(t, "call_1", call["call_id"])
	assert.Equal(t, "weather", call["name"])
	assert.Equal(t, `{"city":"Rio"}`, call["arguments"])
	assert.JSONEq(t, `{"input_tokens":3,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":1},"output_tokens":2,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":5}`, string(must(json.Marshal(got["usage"]))))

	result.FinishReason.Unified = provider.FinishReasonLength
	result.Content = result.Content[1:3]
	w = serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return result, nil }}, body(""))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "incomplete", got["status"])
	assert.Equal(t, map[string]any{"reason": "max_output_tokens"}, got["incomplete_details"])

	for _, tc := range []struct{ name, extra, input string }{
		{"undeclared tool", `,"tools":[` + weatherTool + `]`, `{"city":"Rio"}`},
		{"strict schema violation", `,"tools":[` + strings.Replace(weatherTool, `"type":"function",`, `"type":"function","strict":true,`, 1) + `]`, `{"city":1}`},
	} {
		name := "weather"
		if tc.name == "undeclared tool" {
			name = "other"
		}
		bad := &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "c", ToolName: name, Input: json.RawMessage(tc.input)}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
		w = serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return bad, nil }}, body(tc.extra))
		assert.Equal(t, 502, w.Code, tc.name)
		assert.Contains(t, w.Body.String(), `"code":"upstream_error"`, tc.name)
	}

	truncated := &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "c", ToolName: "weather", Input: json.RawMessage(`{"city":"Ri`)}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonLength}}
	w = serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return truncated, nil }}, body(`,"tools":[`+weatherTool+`]`))
	assert.Equal(t, 502, w.Code, "truncated tool call under length finish")

	w = serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
		return nil, &provider.APICallError{StatusCode: 429, Message: secret}
	}}, body(""))
	assert.Equal(t, 429, w.Code)
	assert.NotContains(t, w.Body.String(), secret)
	assert.JSONEq(t, `{"error":{"message":"rate limit exceeded","type":"rate_limit_error","param":null,"code":"rate_limit_exceeded"}}`, w.Body.String())
}

func TestHandler_RouteBoundary(t *testing.T) {
	c, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: "canonical"}, Model: &fakeModel{}}})
	require.NoError(t, err)
	runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
	require.NoError(t, err)
	h, err := New(runtime)
	require.NoError(t, err)
	_, err = New(nil)
	require.Error(t, err)
	for _, tc := range []struct {
		method, target, contentType string
		status                      int
	}{
		{"POST", "/v1/responses/x", "application/json", 404},
		{"POST", "/v1/responses?x=1", "application/json", 404},
		{"GET", "/v1/responses", "application/json", 405},
		{"POST", "/v1/responses", "text/plain", 415},
		{"POST", "/v1/responses", "application/json", 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", tc.contentType)
		h.ServeHTTP(w, req)
		assert.Equal(t, tc.status, w.Code, tc.method+" "+tc.target)
		assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	}
}

func TestCategoryMapping(t *testing.T) {
	for _, tc := range []struct {
		category execution.Category
		status   int
		code     string
	}{
		{execution.CategoryInvalidRequest, 400, "invalid_request"},
		{execution.CategoryBYOKCredentials, 400, "invalid_request"},
		{execution.CategoryBYOKSelector, 400, "invalid_request"},
		{execution.CategoryGatewayControl, 400, "invalid_request"},
		{execution.CategoryPermission, 403, "permission_denied"},
		{execution.CategoryModelNotFound, 404, "model_not_found"},
		{execution.CategoryFailedDependency, 424, "failed_dependency"},
		{execution.CategoryCatalogConfiguration, 424, "failed_dependency"},
		{execution.CategoryRateLimit, 429, "rate_limit_exceeded"},
		{execution.CategoryCancellation, 499, "canceled"},
		{execution.CategoryUpstream, 502, "upstream_error"},
		{execution.CategoryProviderStream, 502, "upstream_error"},
		{execution.CategoryOverload, 503, "unavailable"},
		{execution.CategoryUnavailable, 503, "unavailable"},
		{execution.CategoryTimeout, 504, "timeout"},
		{execution.CategoryInternal, 500, "internal_error"},
		{0, 500, "internal_error"},
	} {
		status := categoryStatus(tc.category)
		assert.Equal(t, tc.status, status, "category %d", tc.category)
		assert.Equal(t, tc.code, errorFor(status).Code, "category %d", tc.category)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestWriteError_HostStatuses(t *testing.T) {
	for status, code := range map[int]string{401: "invalid_api_key", 413: "request_too_large", 403: "permission_denied", 418: "internal_error"} {
		w := httptest.NewRecorder()
		WriteError(w, status)
		want := status
		if status == 418 {
			want = 500
		}
		assert.Equal(t, want, w.Code)
		assert.Contains(t, w.Body.String(), `"code":"`+code+`"`)
	}
}

func TestHandler_StoreRefusalNamesField(t *testing.T) {
	for _, tc := range []struct {
		name, raw, param string
	}{
		{"absent store", `{"model":"alias","input":"hi"}`, `"param":"store"`},
		{"store true", `{"model":"alias","input":"hi","store":true}`, `"param":"store"`},
		{"other refusal", `{"model":"alias","store":false,"input":"hi","instructions":"x"}`, `"param":null`},
	} {
		w := serve(t, &fakeModel{}, tc.raw)
		assert.Equal(t, 400, w.Code, tc.name)
		assert.Contains(t, w.Body.String(), tc.param, tc.name)
	}
}

func TestHandler_ClientModeRefusal(t *testing.T) {
	w := serve(t, &fakeModel{}, `{"model":"alias","store":false,"input":[{"type":"additional_tools","tools":[{"type":"function","name":"`+secret+`"}]},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, 400, w.Code)
	assert.JSONEq(t, `{"error":{"message":"client request mode is not supported","type":"invalid_request_error","param":null,"code":"unsupported_client_mode"}}`, w.Body.String())
	assert.NotContains(t, w.Body.String(), secret)

	lite := `{"type":"additional_tools","tools":[]},{"role":"user","content":"hi"}`
	for name, raw := range map[string]string{
		"an unknown top-level field": `{"model":"alias","store":false,"surprise":1,"input":[` + lite + `]}`,
		"a custom tool":              `{"model":"alias","store":false,"tools":[{"type":"custom","name":"apply_patch"}],"input":[` + lite + `]}`,
		"no store":                   `{"model":"alias","input":[` + lite + `]}`,
		"store true":                 `{"model":"alias","store":true,"input":[` + lite + `]}`,
	} {
		w := serve(t, &fakeModel{}, raw)
		assert.Equal(t, 400, w.Code, name)
		assert.Contains(t, w.Body.String(), `"code":"unsupported_client_mode"`, name)
	}
	w = serve(t, &fakeModel{}, `{"model":"alias","store":false,"input":[{"role":"user","content":"hi"}],"surprise":1}`)
	assert.NotContains(t, w.Body.String(), "unsupported_client_mode", "a body without the item keeps its own error")
}

func TestHandler_UnsupportedFeatureObserver(t *testing.T) {
	model := &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
		return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
	}}
	c, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: "canonical", Aliases: []string{"alias"}}, Model: execution.Translate(model, execution.Target{Type: execution.TargetOpenAI})}})
	require.NoError(t, err)
	runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
	require.NoError(t, err)
	var seen []string
	h, err := New(runtime, WithUnsupportedFeature(func(_ context.Context, feature string) { seen = append(seen, feature) }))
	require.NoError(t, err)
	send := func(raw string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", Path, strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(w, req)
		return w.Code
	}
	assert.Equal(t, 200, send(body(`,"tools":[{"type":"web_search","external_web_access":false}]`)))
	assert.Equal(t, []string{"web_search"}, seen)
	assert.Equal(t, 200, send(body("")))
	assert.Equal(t, 400, send(body(`,"tools":[{"type":"web_search"}],"tool_choice":{"type":"web_search"}`)))
	assert.Equal(t, []string{"web_search"}, seen, "a refused request and a request without the tool record nothing")
}

func TestNamespaceRoundTrip(t *testing.T) {
	spawn := `{"type":"function","name":"spawn_agent","parameters":{"type":"object","properties":{"task":{"type":"string"}}}}`
	extra := `,"tools":[{"type":"namespace","name":"multi_agent_v1","tools":[` + spawn + `]}]`

	t.Run("unary", func(t *testing.T) {
		var sent []provider.Tool
		w := serve(t, &fakeModel{generate: func(_ context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
			sent = o.Tools
			return &provider.GenerateResult{
				Content:      []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "call_1", ToolName: "multi_agent_v1__spawn_agent", Input: json.RawMessage(`{"task":"x"}`)}},
				FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
			}, nil
		}}, body(extra))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Len(t, sent, 1)
		assert.Equal(t, "multi_agent_v1__spawn_agent", sent[0].Name)
		var got struct {
			Output []map[string]any `json:"output"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Len(t, got.Output, 1)
		assert.Equal(t, "spawn_agent", got.Output[0]["name"])
		assert.Equal(t, "multi_agent_v1", got.Output[0]["namespace"])
	})

	t.Run("streaming", func(t *testing.T) {
		w := serve(t, &fakeModel{parts: []provider.StreamPart{
			{Type: provider.PartStreamStart},
			{Type: provider.PartToolInputStart, ID: "call_1", ToolName: "multi_agent_v1__spawn_agent"},
			{Type: provider.PartToolInputDelta, ID: "call_1", Delta: `{"task":"x"}`},
			{Type: provider.PartToolInputEnd, ID: "call_1"},
			{Type: provider.PartToolCall, ToolCallID: "call_1", ToolName: "multi_agent_v1__spawn_agent", Input: `{"task":"x"}`},
			finishPart(provider.FinishReasonToolCalls),
		}}, body(`,"stream":true`+extra))
		require.Equal(t, 200, w.Code, w.Body.String())
		var done map[string]any
		for _, ev := range events(t, w) {
			switch ev.name {
			case "response.output_item.added", "response.output_item.done":
				item := ev.data["item"].(map[string]any)
				assert.Equal(t, "spawn_agent", item["name"], ev.name)
				assert.Equal(t, "multi_agent_v1", item["namespace"], ev.name)
			case "response.completed":
				done = ev.data
			}
		}
		require.NotNil(t, done)
		item := done["response"].(map[string]any)["output"].([]any)[0].(map[string]any)
		assert.Equal(t, "multi_agent_v1", item["namespace"])
	})

	t.Run("a call to an undeclared tool fails the response", func(t *testing.T) {
		w := serve(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
			return &provider.GenerateResult{
				Content:      []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "call_1", ToolName: "spawn_agent", Input: json.RawMessage(`{}`)}},
				FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
			}, nil
		}}, body(extra))
		assert.Equal(t, 502, w.Code)
	})
}

func TestReasoningEnvelope(t *testing.T) {
	anthropic := execution.Target{Type: execution.TargetAnthropic, ModelID: "model-a"}
	signed := provider.ProviderMetadata{"anthropic": json.RawMessage(`{"signature":"sig-1"}`)}
	reason := func() *provider.GenerateResult {
		return &provider.GenerateResult{
			Content: []provider.GenerateContentPart{
				{Type: provider.ContentReasoning, Text: "thinking"},
				{Type: provider.ContentReasoning, ProviderMetadata: signed},
				{Type: provider.ContentToolCall, ToolCallID: "call_1", ToolName: "weather", Input: json.RawMessage(`{"city":"x"}`)},
			},
			FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
		}
	}
	issue := func(t *testing.T) string {
		w := serveTarget(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return reason(), nil }}, anthropic, body(`,"tools":[`+weatherTool+`]`))
		require.Equal(t, 200, w.Code, w.Body.String())
		var got struct {
			Output []map[string]any `json:"output"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Equal(t, "reasoning", got.Output[0]["type"])
		value, _ := got.Output[0]["encrypted_content"].(string)
		require.NotEmpty(t, value)
		assert.Contains(t, value, envelopePrefix)
		assert.NotContains(t, value, "sig-1", "the signature is encoded, not readable")
		return value
	}
	replay := func(t *testing.T, target execution.Target, value string) (provider.CallOptions, []string) {
		var seen provider.CallOptions
		var dropped []string
		f := &fakeModel{generate: func(_ context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
			seen = o
			return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}
		raw := `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"go"},{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":` + value + `},{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{\"city\":\"x\"}"},{"type":"function_call_output","call_id":"call_1","output":"sunny"}]}`
		w := serveTarget(t, f, target, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
		require.Equal(t, 200, w.Code, w.Body.String())
		return seen, dropped
	}
	assistant := func(o provider.CallOptions) []provider.ContentPart {
		for _, m := range o.Prompt {
			if m.Role == provider.RoleAssistant {
				return m.Content
			}
		}
		return nil
	}

	t.Run("unary round trip to the same model", func(t *testing.T) {
		value := issue(t)
		seen, dropped := replay(t, anthropic, strconv.Quote(value))
		parts := assistant(seen)
		require.Len(t, parts, 3)
		assert.Equal(t, provider.ContentPartTypeReasoning, parts[0].Type)
		assert.Equal(t, "thinking", parts[0].Text)
		assert.Equal(t, provider.ContentPartTypeReasoning, parts[1].Type)
		assert.JSONEq(t, `{"signature":"sig-1"}`, string(parts[1].ProviderOptions["anthropic"].(provider.RawProviderOption).Raw))
		assert.Equal(t, provider.ContentPartTypeToolCall, parts[2].Type)
		assert.Empty(t, dropped)
	})

	t.Run("a different model drops the reasoning and counts it", func(t *testing.T) {
		value := issue(t)
		seen, dropped := replay(t, execution.Target{Type: execution.TargetAnthropic, ModelID: "model-b"}, strconv.Quote(value))
		require.Len(t, assistant(seen), 1)
		assert.Equal(t, []string{featureReasoningDropped}, dropped)
		seen, dropped = replay(t, execution.Target{Type: execution.TargetOpenAI, ModelID: "model-a"}, strconv.Quote(value))
		require.Len(t, assistant(seen), 1)
		assert.Equal(t, []string{featureReasoningDropped}, dropped)
	})

	t.Run("reasoning survives an assistant message before the call", func(t *testing.T) {
		value := issue(t)
		var seen provider.CallOptions
		var dropped []string
		f := &fakeModel{generate: func(_ context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
			seen = o
			return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}
		raw := `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"go"},{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":` + strconv.Quote(value) + `},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"checking"}]},{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{\"city\":\"x\"}"},{"type":"function_call_output","call_id":"call_1","output":"sunny"}]}`
		w := serveTarget(t, f, anthropic, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
		require.Equal(t, 200, w.Code, w.Body.String())
		parts := assistant(seen)
		require.Len(t, parts, 4)
		assert.Equal(t, provider.ContentPartTypeReasoning, parts[0].Type)
		assert.Equal(t, provider.ContentPartTypeReasoning, parts[1].Type)
		assert.Equal(t, provider.ContentPartTypeText, parts[2].Type)
		assert.Equal(t, provider.ContentPartTypeToolCall, parts[3].Type)
		assert.Empty(t, dropped)
	})

	t.Run("several envelopes keep their place in one assistant turn", func(t *testing.T) {
		sealed := func(text string) string {
			served := &servedTarget{sealer: testSealer(t)}
			served.record(anthropic)
			return *served.seal([]envelopePart{{Text: text, Meta: map[string]json.RawMessage{"anthropic": json.RawMessage(`{"signature":"s"}`)}}})
		}
		call := func(id string) string {
			return `{"type":"function_call","call_id":"` + id + `","name":"weather","arguments":"{\"city\":\"x\"}"}`
		}
		reasoning := func(id, text string) string {
			return `{"type":"reasoning","id":"` + id + `","summary":[],"encrypted_content":` + strconv.Quote(sealed(text)) + `}`
		}
		out := func(id string) string {
			return `{"type":"function_call_output","call_id":"` + id + `","output":"sunny"}`
		}
		raw := `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"go"},` +
			reasoning("rs_1", "one") + `,` + call("call_1") + `,` +
			reasoning("rs_2", "two") + `,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"mid"}]},` + call("call_2") + `,` +
			out("call_1") + `,` + out("call_2") + `]}`
		for range 25 {
			var seen provider.CallOptions
			f := &fakeModel{generate: func(_ context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
				seen = o
				return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
			}}
			w := serveTarget(t, f, anthropic, raw)
			require.Equal(t, 200, w.Code, w.Body.String())
			var order []string
			for _, p := range assistant(seen) {
				switch p.Type {
				case provider.ContentPartTypeReasoning:
					order = append(order, "reasoning:"+p.Text)
				case provider.ContentPartTypeText:
					order = append(order, "text")
				case provider.ContentPartTypeToolCall:
					order = append(order, "call:"+p.ToolCallID)
				}
			}
			require.Equal(t, []string{"reasoning:one", "call:call_1", "reasoning:two", "text", "call:call_2"}, order)
		}
	})

	t.Run("one request counts a feature once", func(t *testing.T) {
		valid := issue(t)
		var dropped []string
		f := &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
			return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}
		call := func(id string) string {
			return `{"type":"function_call","call_id":"` + id + `","name":"weather","arguments":"{\"city\":\"x\"}"},{"type":"function_call_output","call_id":"` + id + `","output":"sunny"}`
		}
		raw := `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"go"},{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"opaque"},` + call("call_1") + `,{"type":"reasoning","id":"rs_2","summary":[],"encrypted_content":` + strconv.Quote(valid) + `},` + call("call_2") + `]}`
		w := serveTarget(t, f, execution.Target{Type: execution.TargetAnthropic, ModelID: "model-b"}, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.Equal(t, []string{featureReasoningDropped}, dropped)
	})

	t.Run("a fallback that restores the reasoning is not counted as a drop", func(t *testing.T) {
		value := issue(t)
		r, err := mapRequestWith([]byte(`{"model":"alias","store":false,"tools":[`+weatherTool+`],"input":[{"role":"user","content":"go"},{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":`+strconv.Quote(value)+`},{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{\"city\":\"x\"}"},{"type":"function_call_output","call_id":"call_1","output":"sunny"}]}`), testSealer(t))
		require.NoError(t, err)
		restoreReplays(r, execution.Target{Type: execution.TargetAnthropic, ModelID: "model-b"}, r.options)
		assert.True(t, r.served.wasDropped())
		restoreReplays(r, anthropic, r.options)
		assert.False(t, r.served.wasDropped())
	})

	t.Run("the value hides the provider and model", func(t *testing.T) {
		value := issue(t)
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, envelopePrefix))
		require.NoError(t, err)
		assert.False(t, json.Valid(raw))
		for _, readable := range []string{"anthropic", "model-a", "thinking", "sig-1"} {
			assert.NotContains(t, string(raw), readable)
		}
	})

	t.Run("a value the gateway did not seal is dropped and counted", func(t *testing.T) {
		valid := issue(t)
		forged := envelopePrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"p":"anthropic","m":"model-a","r":[{"t":"x","m":{"anthropic":{"signature":"s"}}}]}`))
		tampered := valid[:len(valid)-2] + "AA"
		other, err := newSealer([]byte(strings.Repeat("z", MinSealKeyBytes)))
		require.NoError(t, err)
		foreign, ok := other.seal(envelope{Version: envelopeVersion, Provider: "anthropic", Model: "model-a", Parts: []envelopePart{{Text: "x", Meta: map[string]json.RawMessage{"anthropic": json.RawMessage(`{"signature":"s"}`)}}}})
		require.True(t, ok)
		for name, value := range map[string]string{"forged": forged, "tampered": tampered, "another key": foreign} {
			seen, dropped := replay(t, anthropic, strconv.Quote(value))
			assert.Len(t, assistant(seen), 1, name)
			assert.Equal(t, []string{featureReasoningDropped}, dropped, name)
		}
	})

	t.Run("only the target's reasoning fields reach the provider", func(t *testing.T) {
		value, ok := testSealer(t).seal(envelope{Version: envelopeVersion, Provider: "anthropic", Model: "model-a", Parts: []envelopePart{{Text: "think", Meta: map[string]json.RawMessage{
			"anthropic": json.RawMessage(`{"signature":"sig-1","cacheControl":{"type":"ephemeral"},"extra":1}`),
			"openai":    json.RawMessage(`{"itemId":"rs_1"}`),
		}}}})
		require.True(t, ok)
		seen, dropped := replay(t, anthropic, strconv.Quote(value))
		parts := assistant(seen)
		require.Len(t, parts, 2)
		require.Len(t, parts[0].ProviderOptions, 1)
		assert.JSONEq(t, `{"signature":"sig-1"}`, string(parts[0].ProviderOptions["anthropic"].(provider.RawProviderOption).Raw))
		assert.Empty(t, dropped)
	})

	t.Run("reasoning on both sides of an assistant message is restored in order", func(t *testing.T) {
		sealed := func(text string) string {
			value, ok := testSealer(t).seal(envelope{Version: envelopeVersion, Provider: "anthropic", Model: "model-a", Parts: []envelopePart{{Text: text, Meta: map[string]json.RawMessage{"anthropic": json.RawMessage(`{"signature":"s"}`)}}}})
			require.True(t, ok)
			return strconv.Quote(value)
		}
		var seen provider.CallOptions
		var dropped []string
		f := &fakeModel{generate: func(_ context.Context, o provider.CallOptions) (*provider.GenerateResult, error) {
			seen = o
			return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}
		raw := `{"model":"alias","store":false,"tools":[` + weatherTool + `],"input":[{"role":"user","content":"go"},` +
			`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":` + sealed("one") + `},` +
			`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"mid"}]},` +
			`{"type":"reasoning","id":"rs_2","summary":[],"encrypted_content":` + sealed("two") + `},` +
			`{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{\"city\":\"x\"}"},` +
			`{"type":"function_call_output","call_id":"call_1","output":"sunny"}]}`
		w := serveTarget(t, f, anthropic, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
		require.Equal(t, 200, w.Code, w.Body.String())
		var order []string
		for _, p := range assistant(seen) {
			switch p.Type {
			case provider.ContentPartTypeReasoning:
				order = append(order, "reasoning:"+p.Text)
			case provider.ContentPartTypeText:
				order = append(order, "text")
			case provider.ContentPartTypeToolCall:
				order = append(order, "call")
			}
		}
		assert.Equal(t, []string{"reasoning:one", "text", "reasoning:two", "call"}, order)
		assert.Empty(t, dropped)
	})

	t.Run("reasoning with no tool call after it is counted as dropped", func(t *testing.T) {
		value := issue(t)
		for name, tail := range map[string]string{
			"before a user message": `{"role":"user","content":"more"}`,
			"at the end":            `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}`,
		} {
			var dropped []string
			f := &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
				return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
			}}
			raw := `{"model":"alias","store":false,"input":[{"role":"user","content":"go"},{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":` + strconv.Quote(value) + `},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]},` + tail + `]}`
			w := serveTarget(t, f, anthropic, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
			require.Equal(t, 200, w.Code, name+": "+w.Body.String())
			assert.Equal(t, []string{featureReasoningDropped}, dropped, name)
		}
	})

	t.Run("a value too large to issue is counted as dropped", func(t *testing.T) {
		huge := strings.Repeat("a", maxEnvelopeSize)
		for name, raw := range map[string]string{
			"unary":     body(`,"tools":[` + weatherTool + `]`),
			"streaming": body(`,"stream":true`),
		} {
			var dropped []string
			f := &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
				return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentReasoning, Text: huge, ProviderMetadata: signed}, {Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
			}, parts: []provider.StreamPart{
				{Type: provider.PartStreamStart},
				{Type: provider.PartReasoningStart, ID: "r1"},
				{Type: provider.PartReasoningDelta, ID: "r1", Delta: huge[:maxEnvelopeSize/2]},
				{Type: provider.PartReasoningDelta, ID: "r1", Delta: huge[:maxEnvelopeSize/2+1], ProviderMetadata: signed},
				{Type: provider.PartReasoningEnd, ID: "r1"},
				finishPart(provider.FinishReasonStop),
			}}
			w := serveTarget(t, f, anthropic, raw, WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
			require.Equal(t, 200, w.Code, name)
			assert.NotContains(t, w.Body.String(), `"encrypted_content":"gwr1.`, name)
			assert.Equal(t, []string{featureReasoningDropped}, dropped, name)
		}
	})

	t.Run("long reasoning with nothing to replay is not counted", func(t *testing.T) {
		huge := strings.Repeat("a", maxEnvelopeSize/2+1)
		var dropped []string
		f := &fakeModel{parts: []provider.StreamPart{
			{Type: provider.PartStreamStart},
			{Type: provider.PartReasoningStart, ID: "r1"},
			{Type: provider.PartReasoningDelta, ID: "r1", Delta: huge},
			{Type: provider.PartReasoningDelta, ID: "r1", Delta: huge},
			{Type: provider.PartReasoningEnd, ID: "r1"},
			finishPart(provider.FinishReasonStop),
		}}
		w := serveTarget(t, f, anthropic, body(`,"stream":true`), WithUnsupportedFeature(func(_ context.Context, feature string) { dropped = append(dropped, feature) }))
		require.Equal(t, 200, w.Code)
		assert.Empty(t, dropped)
	})

	t.Run("a bad value is dropped without refusing the request", func(t *testing.T) {
		valid := issue(t)
		oversized := envelopePrefix + strings.Repeat("A", maxEnvelopeSize)
		for name, value := range map[string]string{
			"foreign":    "opaque-openai-value",
			"not base64": envelopePrefix + "!!!",
			"not json":   envelopePrefix + "bm90LWpzb24",
			"truncated":  valid[:len(valid)/2],
			"oversized":  oversized,
		} {
			seen, dropped := replay(t, anthropic, strconv.Quote(value))
			assert.Len(t, assistant(seen), 1, name)
			assert.Equal(t, []string{featureReasoningDropped}, dropped, name)
		}
		seen, dropped := replay(t, anthropic, "null")
		assert.Len(t, assistant(seen), 1)
		assert.Empty(t, dropped)
	})

	t.Run("reasoning without provider metadata has no envelope", func(t *testing.T) {
		w := serveTarget(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
			return &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentReasoning, Text: "plain"}, {Type: provider.ContentText, Text: "ok"}}, FinishReason: provider.FinishReason{Unified: provider.FinishReasonStop}}, nil
		}}, anthropic, body(""))
		require.Equal(t, 200, w.Code)
		assert.NotContains(t, w.Body.String(), "encrypted_content")
	})

	t.Run("streaming carries the envelope on the done item and the terminal response", func(t *testing.T) {
		w := serveTarget(t, &fakeModel{parts: []provider.StreamPart{
			{Type: provider.PartStreamStart},
			{Type: provider.PartReasoningStart, ID: "r1"},
			{Type: provider.PartReasoningDelta, ID: "r1", Delta: "thinking"},
			{Type: provider.PartReasoningDelta, ID: "r1", ProviderMetadata: signed},
			{Type: provider.PartReasoningEnd, ID: "r1"},
			{Type: provider.PartReasoningStart, ID: "r2", ProviderMetadata: provider.ProviderMetadata{"anthropic": json.RawMessage(`{"redactedData":"zzz"}`)}},
			{Type: provider.PartReasoningEnd, ID: "r2"},
			finishPart(provider.FinishReasonStop),
		}}, anthropic, body(`,"stream":true`))
		require.Equal(t, 200, w.Code, w.Body.String())
		var doneValue, terminalValue string
		for _, ev := range events(t, w) {
			switch ev.name {
			case "response.output_item.done":
				doneValue, _ = ev.data["item"].(map[string]any)["encrypted_content"].(string)
			case "response.completed":
				terminalValue, _ = ev.data["response"].(map[string]any)["output"].([]any)[0].(map[string]any)["encrypted_content"].(string)
			}
		}
		require.NotEmpty(t, doneValue)
		assert.Equal(t, doneValue, terminalValue)
		env, ok := testSealer(t).open(doneValue)
		require.True(t, ok)
		assert.Equal(t, "anthropic", env.Provider)
		assert.Equal(t, "model-a", env.Model)
		require.Len(t, env.Parts, 2)
		assert.Equal(t, "thinking", env.Parts[0].Text)
		assert.JSONEq(t, `{"signature":"sig-1"}`, string(env.Parts[0].Meta["anthropic"]))
		assert.JSONEq(t, `{"redactedData":"zzz"}`, string(env.Parts[1].Meta["anthropic"]))
	})
}
