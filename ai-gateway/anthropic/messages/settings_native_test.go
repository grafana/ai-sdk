package messages

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	anthropicoption "github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/grafana/ai-sdk/providers/openai"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	openaioption "github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_SettingsNativeRequests(t *testing.T) {
	for _, tc := range []struct {
		name     string
		target   execution.Target
		model    func(*httptest.Server) provider.LanguageModel
		response string
		want     string
	}{
		{
			name: "anthropic", target: execution.Target{Type: execution.TargetAnthropic},
			model: func(server *httptest.Server) provider.LanguageModel {
				return anthropic.New("test", "claude-sonnet-4-6", anthropic.WithRequestOptions(anthropicoption.WithBaseURL(server.URL), anthropicoption.WithMaxRetries(0)))
			},
			response: `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
			want:     `{"output_config":{"effort":"high"},"tool_choice":{"type":"auto","disable_parallel_tool_use":true},"max_tokens":8192}`,
		},
		{
			name: "openai", target: execution.Target{Type: execution.TargetOpenAI},
			model: func(server *httptest.Server) provider.LanguageModel {
				return openai.NewResponses("test", "gpt-5", openai.WithRequestOptions(openaioption.WithBaseURL(server.URL), openaioption.WithHTTPClient(server.Client()), openaioption.WithMaxRetries(0)))
			},
			response: `{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
			want:     `{"parallel_tool_calls":false,"max_output_tokens":8192}`,
		},
		{
			name: "compatible", target: execution.Target{Type: execution.TargetOpenAICompatible, ProviderName: "vendor.chat"},
			model: func(server *httptest.Server) provider.LanguageModel {
				return openaicompatible.New("model", openaicompatible.WithAPIKey("test"), openaicompatible.WithBaseURL(server.URL), openaicompatible.WithProviderName("vendor.chat"))
			},
			response: `{"id":"chat_1","model":"model","choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			want:     `{"parallel_tool_calls":false,"max_tokens":8192}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan map[string]json.RawMessage, 1)
			start := httptest.NewServer
			if tc.target.Type == execution.TargetOpenAI {
				start = httptest.NewTLSServer
			}
			backend := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requests <- body
				if tc.target.Type == execution.TargetOpenAICompatible && body["reasoning_effort"] != nil {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"reasoning_effort is not supported","type":"invalid_request_error"}}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer backend.Close()
			h := settingsHandler(t, execution.Translate(tc.model(backend), tc.target))
			settingsRequest(t, h, `,"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{}}}],"output_config":{"effort":"high"},"tool_choice":{"type":"auto","disable_parallel_tool_use":true}`, false)
			require.Len(t, requests, 1)
			got := <-requests
			var want map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(tc.want), &want))
			for key, value := range want {
				require.Contains(t, got, key)
				assert.JSONEq(t, string(value), string(got[key]), key)
			}
			assert.NotContains(t, got, "thinking")
			if tc.target.Type != execution.TargetAnthropic {
				assert.NotContains(t, got, "output_config")
				assert.NotContains(t, got, "reasoning_effort")
				if reasoning := got["reasoning"]; reasoning != nil {
					var values map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(reasoning, &values))
					assert.NotContains(t, values, "effort")
				}
			}
		})
	}
}

func TestHandler_CompatibleUnaryToolArguments(t *testing.T) {
	for _, tc := range []struct {
		name, args, finish string
		wantInput          string
	}{
		{name: "empty", finish: "tool_calls", wantInput: `{}`},
		{name: "blank", args: " \t", finish: "tool_calls", wantInput: `{}`},
		{name: "valid", args: ` {"city":"Oslo"} `, finish: "tool_calls", wantInput: `{"city":"Oslo"}`},
		{name: "malformed", args: "not-json", finish: "tool_calls"},
		{name: "partial blank", args: " \t", finish: "length"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := json.Marshal(tc.args)
			require.NoError(t, err)
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call","type":"function","function":{"name":"lookup","arguments":%s}}]},"finish_reason":%q}]}`, args, tc.finish)
			}))
			t.Cleanup(backend.Close)
			model := openaicompatible.New("model", openaicompatible.WithBaseURL(backend.URL))
			h := settingsHandler(t, execution.Translate(model, execution.Target{Type: execution.TargetOpenAICompatible}))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"alias","max_tokens":100,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if tc.wantInput == "" {
				assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var result messageResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.NotNil(t, result.StopReason)
			assert.Equal(t, stopReasonToolUse, *result.StopReason)
			require.Len(t, result.Content, 1)
			block, err := json.Marshal(result.Content[0])
			require.NoError(t, err)
			assert.JSONEq(t, `{"type":"tool_use","id":"call","name":"lookup","input":`+tc.wantInput+`}`, string(block))
		})
	}
}

func TestMapGenerate_AbsentToolArguments(t *testing.T) {
	result := &provider.GenerateResult{
		Content:      []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "call", ToolName: "lookup"}},
		FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
	}
	_, ok := mapGenerate(result, "alias")
	assert.False(t, ok)
}

func TestMessagesTranslator_PreservesOptions(t *testing.T) {
	for _, existing := range []provider.ProviderOption{
		anthropic.AnthropicOptions{Effort: "low", Thinking: &anthropic.ThinkingConfig{Type: anthropic.ThinkingAdaptive}},
		provider.RawProviderOption{Key: "anthropic", Raw: json.RawMessage(`{"effort":"low","thinking":{"type":"adaptive"},"opaque":9007199254740993}`)},
	} {
		original := provider.BuildProviderOptions(existing)
		before, err := json.Marshal(original)
		require.NoError(t, err)
		in, options, err := mapRequest([]byte(`{"model":"alias","max_tokens":8,"messages":[{"role":"user","content":"hi"}],"tool_choice":{"type":"auto","disable_parallel_tool_use":false}}`))
		require.NoError(t, err)
		options.ProviderOptions = original
		translated, err := messagesTranslator(in)(execution.Target{Type: execution.TargetAnthropic}, options)
		require.NoError(t, err)
		after, err := json.Marshal(original)
		require.NoError(t, err)
		assert.Equal(t, string(before), string(after))
		namespace, ok, err := provider.ResolveOption[map[string]json.RawMessage](translated.ProviderOptions, "anthropic")
		require.NoError(t, err)
		require.True(t, ok)
		assert.JSONEq(t, `"low"`, string(namespace["effort"]))
		assert.JSONEq(t, `{"type":"adaptive"}`, string(namespace["thinking"]))
		assert.Equal(t, "false", string(namespace["disableParallelToolUse"]))
		if opaque, ok := namespace["opaque"]; ok {
			assert.Equal(t, "9007199254740993", string(opaque))
		}
	}
}

func TestMessagesTranslator_TransformedTools(t *testing.T) {
	in, options, err := mapRequest([]byte(`{"model":"alias","max_tokens":8,"stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[
		{"name":"Read","eager_input_streaming":true},{"name":"Edit","eager_input_streaming":false}
	]}`))
	require.NoError(t, err)
	translate := messagesTranslator(in)
	target := execution.Target{Type: execution.TargetAnthropic}

	assertOptions := func(t *testing.T, tool provider.Tool, want string) {
		t.Helper()
		raw, err := json.Marshal(tool.ProviderOptions)
		require.NoError(t, err)
		assert.JSONEq(t, want, string(raw), tool.Name)
	}

	t.Run("filtered", func(t *testing.T) {
		filtered := execution.CloneOptions(options)
		filtered.Tools = filtered.Tools[1:]
		filtered.Tools[0].ProviderOptions = provider.BuildProviderOptions(anthropic.CacheControlWithTTL("ephemeral", "1h"))
		got, err := translate(target, filtered)
		require.NoError(t, err)
		require.Len(t, got.Tools, 1)
		assertOptions(t, got.Tools[0], `{"anthropic":{"cacheControl":{"type":"ephemeral","ttl":"1h"},"eagerInputStreaming":false}}`)
	})

	t.Run("reordered and extended", func(t *testing.T) {
		read, edit := options.Tools[0], options.Tools[1]
		read.ProviderOptions = provider.BuildProviderOptions(
			provider.RawProviderOption{Key: "anthropic", Raw: json.RawMessage(`{"allowedCallers":["direct"]}`)},
			provider.RawProviderOption{Key: "other", Raw: json.RawMessage(`{"keep":true}`)},
		)
		deferLoading := true
		edit.ProviderOptions = provider.BuildProviderOptions(anthropic.AnthropicToolOptions{DeferLoading: &deferLoading})
		transformed := execution.CloneOptions(options)
		transformed.Tools = []provider.Tool{
			edit, read,
			{Type: provider.ToolTypeFunction, Name: "Search"},
			{Type: provider.ToolTypeProvider, Name: "web_search", ID: "anthropic.web_search"},
		}
		before, err := json.Marshal(transformed.Tools)
		require.NoError(t, err)
		got, err := translate(target, execution.CloneOptions(transformed))
		require.NoError(t, err)
		require.Len(t, got.Tools, 4)
		assertOptions(t, got.Tools[0], `{"anthropic":{"deferLoading":true,"eagerInputStreaming":false}}`)
		assertOptions(t, got.Tools[1], `{"anthropic":{"allowedCallers":["direct"],"eagerInputStreaming":true},"other":{"keep":true}}`)
		assertOptions(t, got.Tools[2], `{"anthropic":{"eagerInputStreaming":false}}`)
		assert.Nil(t, got.Tools[3].ProviderOptions)
		after, err := json.Marshal(transformed.Tools)
		require.NoError(t, err)
		assert.Equal(t, before, after, "a later attempt must see the original tool options")
	})
}
