package openaicompatible

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareRequest_ReasoningEffortPresence(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for _, tc := range []struct {
			name, raw string
			reasoning provider.ReasoningEffort
			want      string
			warning   bool
		}{
			{name: "null", raw: `{"reasoningEffort":null}`, want: `null`},
			{name: "null over root", raw: `{"reasoningEffort":null}`, reasoning: provider.ReasoningHigh, want: `null`},
			{name: "raw null", raw: `{"reasoning_effort":null}`, want: `null`},
			{name: "raw string", raw: `{"reasoning_effort":"low"}`, want: `"low"`},
			{name: "empty over root", raw: `{"reasoningEffort":""}`, reasoning: provider.ReasoningHigh, want: `""`},
			{name: "typed over raw", raw: `{"reasoningEffort":"high","reasoning_effort":"low"}`, want: `"high"`, warning: true},
			{name: "null over raw", raw: `{"reasoningEffort":null,"reasoning_effort":"low"}`, want: `null`, warning: true},
			{name: "root over raw", raw: `{"reasoning_effort":null}`, reasoning: provider.ReasoningNone, want: `"none"`, warning: true},
			{name: "absent", raw: `{}`},
		} {
			t.Run(tc.name+map[bool]string{false: "/generate", true: "/stream"}[streaming], func(t *testing.T) {
				m := &model{modelID: "test", providerName: defaultProviderName, baseURL: defaultBaseURL}
				warnings, request, _, err := m.prepareRequest(provider.CallOptions{Reasoning: tc.reasoning, ProviderOptions: provider.ProviderOptions{"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(tc.raw)}}}, streaming)
				require.NoError(t, err)
				var body map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(request, &body))
				assert.Equal(t, tc.want, string(body["reasoning_effort"]))
				assert.NotContains(t, body, "reasoningEffort")
				if tc.warning {
					assert.Equal(t, []provider.Warning{protectedFieldWarning("reasoning_effort")}, warnings)
				} else {
					assert.Empty(t, warnings)
				}
			})
		}
	}
}

func TestOpenAIOptions_ReasoningEffortJSON(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"absent", `{}`, `{}`},
		{"null", `{"reasoningEffort":null}`, `{"reasoningEffort":null}`},
		{"empty", `{"reasoningEffort":""}`, `{"reasoningEffort":""}`},
		{"string", `{"reasoningEffort":"high","user":"alice","strictJsonSchema":false}`, `{"reasoningEffort":"high","user":"alice","strictJsonSchema":false}`},
		{"last null", `{"reasoningEffort":"high","reasoningEffort":null}`, `{"reasoningEffort":null}`},
		{"last string", `{"reasoningEffort":null,"reasoningEffort":"low"}`, `{"reasoningEffort":"low"}`},
		{"case matching", `{"ReasoningEffort":null}`, `{"reasoningEffort":null}`},
		{"case matching duplicate", `{"reasoningEffort":"high","REASONINGEFFORT":null}`, `{"reasoningEffort":null}`},
		{"ordinary fields", `{"USER":"alice","strictJsonSchema":true,"strictJsonSchema":false,"additional":1}`, `{"user":"alice","strictJsonSchema":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opts OpenAIOptions
			require.NoError(t, json.Unmarshal([]byte(tc.input), &opts))
			encoded, err := json.Marshal(opts)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(encoded))
		})
	}
	for _, raw := range []string{`1`, `true`, `[]`, `{}`} {
		var opts OpenAIOptions
		assert.Error(t, json.Unmarshal([]byte(`{"reasoningEffort":`+raw+`}`), &opts))
		assert.Error(t, json.Unmarshal([]byte(`{"reasoningEffort":`+raw+`,"reasoningEffort":"low"}`), &opts))
	}
}

func TestOpenAIOptions_EmbeddedEffort(t *testing.T) {
	type extended struct {
		OpenAIOptions
		Extra string `json:"extra"`
	}
	for _, tc := range []struct {
		name   string
		effort Effort
		want   string
	}{
		{"unset", Effort{}, `{"extra":"kept"}`},
		{"null", EffortNull(), `{"extra":"kept","reasoningEffort":null}`},
		{"empty", EffortValue(""), `{"extra":"kept","reasoningEffort":""}`},
		{"value", EffortValue("high"), `{"extra":"kept","reasoningEffort":"high"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := extended{OpenAIOptions: OpenAIOptions{ReasoningEffort: tc.effort}, Extra: "kept"}
			encoded, err := json.Marshal(opts)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(encoded))
			var decoded extended
			require.NoError(t, json.Unmarshal(encoded, &decoded))
			assert.Equal(t, opts, decoded)
		})
	}
}

func TestReadOpenAIOptions_ReasoningEffortNamespaces(t *testing.T) {
	raw := func(key, value string) provider.ProviderOption {
		return provider.RawProviderOption{Key: key, Raw: json.RawMessage(value)}
	}
	for _, tc := range []struct {
		name          string
		portable      OpenAIOptions
		custom, camel string
		want          any
		present       bool
	}{
		{name: "custom null overrides portable", portable: OpenAIOptions{ReasoningEffort: EffortValue("high")}, custom: `{"reasoningEffort":null}`, present: true},
		{name: "custom string overrides portable null", portable: OpenAIOptions{ReasoningEffort: EffortNull()}, custom: `{"reasoningEffort":"low"}`, want: "low", present: true},
		{name: "custom absent preserves portable null", portable: OpenAIOptions{ReasoningEffort: EffortNull()}, custom: `{}`, present: true},
		{name: "custom empty overrides portable", portable: OpenAIOptions{ReasoningEffort: EffortValue("high")}, custom: `{"reasoningEffort":""}`, want: "", present: true},
		{name: "camel null overrides legacy", custom: `{"reasoningEffort":"high"}`, camel: `{"reasoningEffort":null}`, present: true},
		{name: "camel string overrides legacy null", custom: `{"reasoningEffort":null}`, camel: `{"reasoningEffort":"low"}`, want: "low", present: true},
		{name: "raw fallback does not erase portable", portable: OpenAIOptions{ReasoningEffort: EffortNull()}, custom: `{"reasoning_effort":"low"}`, present: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := provider.ProviderOptions{"openaiCompatible": tc.portable, "test-provider": raw("test-provider", tc.custom)}
			if tc.camel != "" {
				options["testProvider"] = raw("testProvider", tc.camel)
			}
			opts, err := readOpenAIOptions(options, "test-provider.chat")
			require.NoError(t, err)
			effort, present := resolvedReasoningEffort(provider.ReasoningProviderDefault, opts)
			assert.Equal(t, tc.want, effort)
			assert.Equal(t, tc.present, present)
		})
	}
}

func TestReasoningEffort_HTTP(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for _, tc := range []struct{ name, raw, want string }{
			{"explicit null", `{"reasoningEffort":null}`, `null`},
			{"raw null", `{"reasoning_effort":null}`, `null`},
			{"raw string", `{"reasoning_effort":"low"}`, `"low"`},
		} {
			t.Run(tc.name+map[bool]string{false: "/generate", true: "/stream"}[streaming], func(t *testing.T) {
				requests := make(chan []byte, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					requests <- body
					if streaming {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					} else {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hello"},"finish_reason":"stop"}]}`)
					}
				}))
				defer server.Close()
				transformCalls := 0
				model := New("test", WithBaseURL(server.URL), WithRequestTransform(func(body map[string]any) (map[string]any, error) {
					transformCalls++
					encoded, err := json.Marshal(body["reasoning_effort"])
					require.NoError(t, err)
					assert.Equal(t, tc.want, string(encoded))
					assert.Contains(t, body, "reasoning_effort")
					body["transformed"] = true
					return body, nil
				}))
				opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, ProviderOptions: provider.ProviderOptions{"openaiCompatible": provider.RawProviderOption{Key: "openaiCompatible", Raw: json.RawMessage(tc.raw)}}}
				var metadata *provider.RequestMetadata
				if streaming {
					result, err := model.DoStream(context.Background(), opts)
					require.NoError(t, err)
					metadata = result.Request
					parts := collectStreamParts(result)
					require.NotEmpty(t, parts)
					assert.Empty(t, parts[0].Warnings)
				} else {
					result, err := model.DoGenerate(context.Background(), opts)
					require.NoError(t, err)
					metadata = result.Request
					assert.Empty(t, result.Warnings)
				}
				require.NotNil(t, metadata)
				body := <-requests
				assert.Equal(t, json.RawMessage(body), metadata.Body)
				assert.Equal(t, 1, transformCalls)
				var request map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(body, &request))
				assert.Equal(t, tc.want, string(request["reasoning_effort"]))
				assert.Equal(t, "true", string(request["transformed"]))
			})
		}
	}
}
