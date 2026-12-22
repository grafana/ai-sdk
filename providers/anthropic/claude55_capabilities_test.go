package anthropic

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildParams_AdaptiveOnlyClaudeRequests(t *testing.T) {
	tools := []provider.Tool{
		{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Type: provider.ToolTypeFunction, Name: "search", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	temp, topP, topK := 0.5, 0.9, 10
	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)
	for _, modelID := range []string{"claude-opus-5-5", "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-1", "claude-fable-5-2"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", modelID, stream), func(t *testing.T) {
				build := func(opts provider.CallOptions) (map[string]json.RawMessage, []provider.Warning) {
					t.Helper()
					p, _, warnings, _, err := buildParams(modelID, opts, stream)
					require.NoError(t, err)
					raw, err := json.Marshal(p)
					require.NoError(t, err)
					var body map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(raw, &body))
					assert.Equal(t, "128000", string(body["max_tokens"]))
					return body, warnings
				}

				body, warnings := build(provider.CallOptions{
					Reasoning: provider.ReasoningNone, Temperature: &temp, TopP: &topP, TopK: &topK,
					Tools: tools, ToolChoice: &provider.ToolChoice{Type: provider.ToolChoiceRequired},
				})
				assert.NotContains(t, body, "thinking")
				for _, feature := range []string{"temperature", "topP", "topK", "reasoning", "toolChoice"} {
					assert.Condition(t, func() bool {
						for _, warning := range warnings {
							if warning.Feature == feature {
								return true
							}
						}
						return false
					}, feature)
				}
				assert.NotContains(t, body, "temperature")
				assert.NotContains(t, body, "top_p")
				assert.NotContains(t, body, "top_k")
				assert.JSONEq(t, `{"effort":"low"}`, string(body["output_config"]))
				assert.JSONEq(t, `{"type":"auto"}`, string(body["tool_choice"]))
				var wireTools []map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(body["tools"], &wireTools))
				assert.Len(t, wireTools, 2)

				body, warnings = build(provider.CallOptions{
					Reasoning: provider.ReasoningXHigh,
					Tools:     tools, ToolChoice: &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "search"},
				})
				assertThinkingJSON(t, body["thinking"], `{"type":"adaptive","display":"summarized"}`)
				assert.JSONEq(t, `{"effort":"xhigh"}`, string(body["output_config"]))
				assert.JSONEq(t, `{"type":"auto"}`, string(body["tool_choice"]))
				require.NoError(t, json.Unmarshal(body["tools"], &wireTools))
				require.Len(t, wireTools, 1)
				assert.Equal(t, `"search"`, string(wireTools[0]["name"]))
				require.Len(t, warnings, 1)
				assert.Equal(t, "toolChoice", warnings[0].Feature)

				body, warnings = build(provider.CallOptions{
					ResponseFormat: &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: schema},
					ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{
						StructuredOutputMode: StructuredOutputJSONTool,
						Thinking:             &ThinkingConfig{Type: ThinkingEnabled, BudgetTokens: 4000},
					}),
				})
				assert.JSONEq(t, `{"type":"adaptive"}`, string(body["thinking"]))
				assert.JSONEq(t, `{"format":{"type":"json_schema","schema":`+string(schema)+`}}`, string(body["output_config"]))
				assert.NotContains(t, body, "tools")
				require.Len(t, warnings, 2)
			})
		}
	}
}
