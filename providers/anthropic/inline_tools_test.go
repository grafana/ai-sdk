package anthropic

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModel_InlineToolDefinitions(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, tc := range []struct{ name, tool, want string }{
			{"function", `{"type":"function","name":"lookup","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`, `{"name":"lookup","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}`},
			{"provider", `{"type":"provider","name":"search","id":"anthropic.web_search_20250305","args":{"maxUses":2}}`, `{"type":"web_search_20250305","name":"web_search","max_uses":2}`},
		} {
			t.Run(fmt.Sprintf("stream=%t/%s", stream, tc.name), func(t *testing.T) {
				msg := provider.NewSystemMessage("")
				msg.ProviderOptions = provider.ProviderOptions{"anthropic": provider.RawProviderOption{Key: "anthropic", Raw: json.RawMessage(`{"toolChanges":[{"type":"tool_addition","tool":` + tc.tool + `}]}`)}}
				calls := 0
				m := New("test-key", "claude-sonnet-4-5", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					var body struct {
						Messages []struct {
							Role    string `json:"role"`
							Content []struct {
								Type string `json:"type"`
								Tool struct {
									Type       string          `json:"type"`
									Definition json.RawMessage `json:"definition"`
								} `json:"tool"`
							} `json:"content"`
						} `json:"messages"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					require.Len(t, body.Messages, 2)
					require.Len(t, body.Messages[1].Content, 1)
					assert.Equal(t, "tool_definition", body.Messages[1].Content[0].Tool.Type)
					assert.JSONEq(t, tc.want, string(body.Messages[1].Content[0].Tool.Definition))
					assert.Contains(t, r.Header.Get("Anthropic-Beta"), "inline-tools-2026-09-15")
					assert.NotContains(t, r.Header.Get("Anthropic-Beta"), "mid-conversation-tool-changes-2026-07-01")
					return structuredOutputResponse(r, "claude-sonnet-4-5", `{}`, false, stream), nil
				})})))
				opts := provider.CallOptions{MaxOutputTokens: new(2048), Prompt: []provider.Message{provider.UserText("hello"), msg}}
				if stream {
					result, err := m.DoStream(t.Context(), opts)
					require.NoError(t, err)
					for part := range result.Stream {
						assert.NotEqual(t, provider.PartError, part.Type)
					}
				} else {
					_, err := m.DoGenerate(t.Context(), opts)
					require.NoError(t, err)
				}
				assert.Equal(t, 1, calls)
			})
		}
	}
}

func inlineTestMessage(tool provider.Tool) provider.Message {
	msg := provider.NewSystemMessage("")
	msg.ProviderOptions = provider.BuildProviderOptions(AnthropicSystemMessageOptions{ToolChanges: []ToolChange{{Type: ToolAddition, Tool: &tool}}})
	return msg
}

func inlineTestFunction(name string) provider.Tool {
	return provider.Tool{Type: provider.ToolTypeFunction, Name: name, InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}
}

func TestModel_InlineToolChoiceRestrictions(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, tc := range []struct {
			name                                         string
			choice                                       provider.ToolChoiceType
			model                                        string
			jsonTool, manual, initial, history, matching bool
			wantError                                    bool
		}{
			{name: "named-rejecting", choice: provider.ToolChoiceTool, model: "claude-sonnet-5-5", wantError: true},
			{name: "named-manual", choice: provider.ToolChoiceTool, manual: true, wantError: true},
			{name: "named-json", choice: provider.ToolChoiceTool, jsonTool: true, wantError: true},
			{name: "none-json", choice: provider.ToolChoiceNone, jsonTool: true, wantError: true},
			{name: "named-json-history", choice: provider.ToolChoiceTool, jsonTool: true, history: true, wantError: true},
			{name: "none-json-history", choice: provider.ToolChoiceNone, jsonTool: true, history: true, wantError: true},
			{name: "named-json-initial-ignored", choice: provider.ToolChoiceTool, jsonTool: true, initial: true},
			{name: "none-json-initial-ignored", choice: provider.ToolChoiceNone, jsonTool: true, initial: true},
			{name: "named-json-match", choice: provider.ToolChoiceTool, jsonTool: true, matching: true},
			{name: "named-fallback-match", choice: provider.ToolChoiceTool, manual: true, matching: true},
			{name: "auto-json", choice: provider.ToolChoiceAuto, jsonTool: true},
			{name: "required-json", choice: provider.ToolChoiceRequired, jsonTool: true},
			{name: "named-enforced", choice: provider.ToolChoiceTool},
			{name: "none-enforced", choice: provider.ToolChoiceNone},
		} {
			t.Run(fmt.Sprintf("stream=%t/%s", stream, tc.name), func(t *testing.T) {
				modelID := tc.model
				if modelID == "" {
					modelID = "claude-sonnet-4-5"
				}
				tool := inlineTestFunction("other")
				if tc.matching {
					tool.Name = "lookup"
				}
				msg := inlineTestMessage(tool)
				prompt := []provider.Message{provider.UserText("hello"), msg}
				if tc.initial {
					prompt = []provider.Message{msg, provider.UserText("hello")}
				}
				if tc.history {
					prompt = append(prompt, provider.AssistantText("hi"), provider.UserText("again"))
				}
				options := AnthropicOptions{}
				if tc.manual {
					options.Thinking = &ThinkingConfig{Type: ThinkingEnabled, BudgetTokens: 1024}
				}
				opts := provider.CallOptions{MaxOutputTokens: new(2048), Prompt: prompt, Tools: []provider.Tool{inlineTestFunction("lookup")}, ToolChoice: &provider.ToolChoice{Type: tc.choice, ToolName: "lookup"}, ProviderOptions: provider.BuildProviderOptions(options)}
				if tc.jsonTool {
					opts.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object","additionalProperties":true}`)}
				}
				calls := 0
				m := New("test-key", modelID, WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					return structuredOutputResponse(r, modelID, `{}`, tc.jsonTool, stream), nil
				})})))
				var err error
				if stream {
					var result *provider.StreamResult
					result, err = m.DoStream(t.Context(), opts)
					if err == nil {
						for part := range result.Stream {
							assert.NotEqual(t, provider.PartError, part.Type)
						}
					}
				} else {
					_, err = m.DoGenerate(t.Context(), opts)
				}
				if tc.wantError {
					require.ErrorContains(t, err, "conflicts with tool choice")
					assert.Zero(t, calls)
				} else {
					require.NoError(t, err)
					assert.Equal(t, 1, calls)
				}
			})
		}
	}
}

func TestBuildParams_InlineToolEdges(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			t.Run("choices_without_declared_tools", func(t *testing.T) {
				for _, choice := range []provider.ToolChoiceType{provider.ToolChoiceAuto, provider.ToolChoiceNone, provider.ToolChoiceRequired, provider.ToolChoiceTool} {
					t.Run(string(choice), func(t *testing.T) {
						opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(inlineTestFunction("lookup"))}, ToolChoice: &provider.ToolChoice{Type: choice, ToolName: "lookup"}, ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{DisableParallelToolUse: new(true)})}
						p, _, _, _, err := buildParams("claude-sonnet-4-5", opts, stream)
						require.NoError(t, err)
						wire, err := json.Marshal(p.ToolChoice)
						require.NoError(t, err)
						expected := `{"type":"` + string(choice) + `","disable_parallel_tool_use":true}`
						if choice == provider.ToolChoiceRequired {
							expected = `{"type":"any","disable_parallel_tool_use":true}`
						}
						if choice == provider.ToolChoiceTool {
							expected = `{"type":"tool","name":"lookup","disable_parallel_tool_use":true}`
						}
						if choice == provider.ToolChoiceNone {
							expected = `{"type":"none"}`
						}
						assert.JSONEq(t, expected, string(wire))
					})
				}
			})
			t.Run("computer_ignored", func(t *testing.T) {
				tool := provider.Tool{Type: provider.ToolTypeProvider, Name: "desktop", ID: "anthropic.computer_20251124", Args: map[string]json.RawMessage{"displayWidthPx": json.RawMessage(`100`), "displayHeightPx": json.RawMessage(`100`)}}
				p, mapping, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(tool)}}, stream)
				require.NoError(t, err)
				require.Len(t, p.Messages, 1)
				require.Len(t, warnings, 1)
				assert.Contains(t, warnings[0].Message, "cannot be added by value")
				assert.Equal(t, "computer", mapping.toCustomToolName("computer"))
				assert.NotContains(t, p.Betas, inlineToolsBeta)
			})
			t.Run("vertex_ignored", func(t *testing.T) {
				p, _, warnings, _, err := buildParamsWithCapabilities("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(inlineTestFunction("lookup"))}}, stream, vertexProviderCapabilities)
				require.NoError(t, err)
				require.Len(t, p.Messages, 1)
				require.Len(t, warnings, 1)
				assert.Equal(t, "providerOptions.anthropic.toolChanges", warnings[0].Feature)
				assert.NotContains(t, p.Betas, inlineToolsBeta)
			})
			t.Run("provider_mapping_and_numeric_arguments", func(t *testing.T) {
				tool := provider.Tool{Type: provider.ToolTypeProvider, Name: "fetch", ID: "anthropic.web_fetch_20250910", Args: map[string]json.RawMessage{"maxUses": json.RawMessage(`1.5`), "maxContentTokens": json.RawMessage(`2e2`)}}
				msg := inlineTestMessage(tool)
				opt := msg.ProviderOptions["anthropic"].(AnthropicSystemMessageOptions)
				opt.ToolChanges = append(opt.ToolChanges, ToolChange{Type: ToolRemoval, ToolName: "fetch"})
				msg.ProviderOptions = provider.BuildProviderOptions(opt)
				p, mapping, _, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), msg}}, stream)
				require.NoError(t, err)
				assert.Equal(t, "fetch", mapping.toCustomToolName("web_fetch"))
				assert.Equal(t, "web_fetch", p.Messages[1].OfSystem.Content[1].OfToolRemoval.Tool.OfToolReference.Name)
				wire, err := json.Marshal(p.Messages[1])
				require.NoError(t, err)
				assert.Contains(t, string(wire), `"max_uses":1.5`)
				assert.Contains(t, string(wire), `"max_content_tokens":2e2`)
				assert.NotContains(t, p.Betas, midConversationToolChangesBeta)
				declared := tool
				declared.Name = "declared"
				_, mapping, _, _, err = buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), msg}, Tools: []provider.Tool{declared}}, stream)
				require.NoError(t, err)
				assert.Equal(t, "declared", mapping.toCustomToolName("web_fetch"))
			})
		})
	}
}

func TestBuildParams_InlineToolCache(t *testing.T) {
	for _, tc := range []struct {
		name, text  string
		own, remove bool
		want        string
	}{
		{name: "message", want: `{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","input_schema":{"type":"object","properties":{},"additionalProperties":false}}},"cache_control":{"type":"ephemeral","ttl":"1h"}}`},
		{name: "own", own: true, want: `{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","input_schema":{"type":"object","properties":{},"additionalProperties":false},"cache_control":{"type":"ephemeral","ttl":"5m"}}}}`},
		{name: "text", text: "new tools", want: `{"type":"text","text":"new tools","cache_control":{"type":"ephemeral","ttl":"1h"}}`},
		{name: "last_removal", remove: true, want: `{"type":"tool_removal","tool":{"type":"tool_reference","name":"old"},"cache_control":{"type":"ephemeral","ttl":"1h"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := inlineTestFunction("lookup")
			if tc.own {
				tool.ProviderOptions = provider.BuildProviderOptions(AnthropicCacheControl{CacheType: "ephemeral", TTL: "5m"})
			}
			msg := provider.NewSystemMessage(tc.text)
			options := AnthropicSystemMessageOptions{ToolChanges: []ToolChange{{Type: ToolAddition, Tool: &tool}}, CacheControl: &CacheControlType{Type: "ephemeral", TTL: "1h"}}
			if tc.remove {
				options.ToolChanges = append(options.ToolChanges, ToolChange{Type: ToolRemoval, ToolName: "old"})
			}
			msg.ProviderOptions = provider.BuildProviderOptions(options)
			p, _, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), msg}}, false)
			require.NoError(t, err)
			assert.Empty(t, warnings)
			content := p.Messages[1].OfSystem.Content
			index := len(content) - 1
			if tc.text != "" {
				index = 0
			}
			wire, err := json.Marshal(content[index])
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(wire))
		})
	}
}

func TestToolChange_JSONRoundTrip(t *testing.T) {
	for _, tool := range []provider.Tool{inlineTestFunction("lookup"), {Type: provider.ToolTypeProvider, Name: "shell", ID: "anthropic.bash_20250124"}} {
		t.Run(tool.Name, func(t *testing.T) {
			original := AnthropicSystemMessageOptions{ToolChanges: []ToolChange{{Type: ToolAddition, Tool: &tool}}}
			data, err := json.Marshal(provider.BuildProviderOptions(original))
			require.NoError(t, err)
			var options provider.ProviderOptions
			require.NoError(t, json.Unmarshal(data, &options))
			resolved, err := resolveAnthropicSystemMessageOptions(options)
			require.NoError(t, err)
			assert.Equal(t, original, resolved)
		})
	}
	for _, tc := range []struct {
		name, raw string
		wantError bool
	}{
		{name: "missing_tool", raw: `{"type":"tool_addition"}`, wantError: true},
		{name: "null_tool", raw: `{"type":"tool_addition","tool":null}`, wantError: true},
		{name: "missing_name", raw: `{"type":"tool_addition","tool":{"type":"function","inputSchema":{}}}`, wantError: true},
		{name: "missing_schema", raw: `{"type":"tool_addition","tool":{"type":"function","name":"a"}}`, wantError: true},
		{name: "invalid_schema", raw: `{"type":"tool_addition","tool":{"type":"function","name":"a","inputSchema":[]}}`, wantError: true},
		{name: "missing_provider_id", raw: `{"type":"tool_addition","tool":{"type":"provider","name":"a","args":{}}}`, wantError: true},
		{name: "invalid_provider_args", raw: `{"type":"tool_addition","tool":{"type":"provider","name":"a","id":"anthropic.bash_20250124","args":null}}`, wantError: true},
		{name: "removal_by_value", raw: `{"type":"tool_removal","tool":{"type":"function","name":"a","inputSchema":{}}}`, wantError: true},
		{name: "reference_wins", raw: `{"type":"tool_addition","toolName":"a","tool":"ignored"}`},
		{name: "empty_reference_wins", raw: `{"type":"tool_addition","toolName":"","tool":"ignored"}`},
		{name: "invalid_reference_falls_back_to_definition", raw: `{"type":"tool_addition","toolName":42,"tool":{"type":"function","name":"a","inputSchema":{}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := provider.ProviderOptions{"anthropic": provider.RawProviderOption{Key: "anthropic", Raw: json.RawMessage(`{"toolChanges":[` + tc.raw + `]}`)}}
			_, err := resolveAnthropicSystemMessageOptions(raw)
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
	change := ToolChange{Type: ToolRemoval}
	data, err := json.Marshal(change)
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"tool_removal","toolName":""}`, string(data))
}

func TestBuildParams_InlineToolBetas(t *testing.T) {
	t.Run("ignored_initial_still_collects_definition_betas", func(t *testing.T) {
		tool := inlineTestFunction("lookup")
		tool.ProviderOptions = provider.BuildProviderOptions(AnthropicToolOptions{AllowedCallers: []string{"direct"}})
		p, _, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{inlineTestMessage(tool), provider.UserText("hello")}}, false)
		require.NoError(t, err)
		require.Len(t, p.Messages, 1)
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0].Message, "initial system")
		assert.Contains(t, p.Betas, anthropic.AnthropicBeta("advanced-tool-use-2025-11-20"))
		assert.NotContains(t, p.Betas, inlineToolsBeta)
		assert.NotContains(t, p.Betas, midConversationToolChangesBeta)
	})
	t.Run("ignored_definition_with_text_needs_no_tool_beta", func(t *testing.T) {
		tool := provider.Tool{Type: provider.ToolTypeProvider, Name: "desktop", ID: "anthropic.computer_20251124"}
		msg := inlineTestMessage(tool)
		msg.Content = provider.NewSystemMessage("still instructions").Content
		p, _, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.NewSystemMessage("initial"), provider.UserText("hello"), msg}}, false)
		require.NoError(t, err)
		require.Len(t, warnings, 1)
		assert.NotContains(t, p.Betas, inlineToolsBeta)
		assert.NotContains(t, p.Betas, midConversationToolChangesBeta)
	})
	t.Run("separate_reference_message_keeps_its_beta", func(t *testing.T) {
		reference := provider.NewSystemMessage("")
		reference.ProviderOptions = provider.BuildProviderOptions(AnthropicSystemMessageOptions{ToolChanges: []ToolChange{{Type: ToolRemoval, ToolName: "old"}}})
		p, _, _, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), reference, inlineTestMessage(inlineTestFunction("lookup"))}}, false)
		require.NoError(t, err)
		assert.Contains(t, p.Betas, inlineToolsBeta)
		assert.Contains(t, p.Betas, midConversationToolChangesBeta)
	})
}

func TestModel_InlineToolResponseAliases(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			tool := provider.Tool{Type: provider.ToolTypeProvider, Name: "search", ID: "anthropic.web_search_20250305"}
			opts := provider.CallOptions{MaxOutputTokens: new(2048), Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(tool)}}
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"server_tool_use","id":"call_1","name":"web_search","input":{"command":"pwd"}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`
				contentType := "application/json"
				if stream {
					contentType = "text/event-stream"
					body = "event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}` + "\n\n" +
						"event: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"call_1","name":"web_search","input":{}}}` + "\n\n" +
						"event: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"pwd\"}"}}` + "\n\n" +
						"event: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}` + "\n\n" +
						"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}` + "\n\n" +
						"event: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n"
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			m := New("test-key", "claude-sonnet-4-5", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
			if stream {
				result, err := m.DoStream(t.Context(), opts)
				require.NoError(t, err)
				found := false
				for part := range result.Stream {
					assert.NotEqual(t, provider.PartError, part.Type)
					if part.Type == provider.PartToolCall {
						found = true
						assert.Equal(t, "search", part.ToolName)
					}
				}
				assert.True(t, found)
			} else {
				result, err := m.DoGenerate(t.Context(), opts)
				require.NoError(t, err)
				require.Len(t, result.Content, 1)
				assert.Equal(t, "search", result.Content[0].ToolName)
			}
		})
	}
}

func TestBuildParams_InlineToolCacheBudgetOrder(t *testing.T) {
	cached := func(name string) provider.Tool {
		tool := inlineTestFunction(name)
		tool.ProviderOptions = provider.BuildProviderOptions(AnthropicCacheControl{CacheType: "ephemeral", TTL: "5m"})
		return tool
	}
	p, _, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(cached("inline"))}, Tools: []provider.Tool{cached("a"), cached("b"), cached("c"), cached("d")}}, false)
	require.NoError(t, err)
	data, err := json.Marshal(p)
	require.NoError(t, err)
	var wire struct {
		Messages []struct {
			Content []struct {
				Tool struct {
					Definition map[string]json.RawMessage `json:"definition"`
				} `json:"tool"`
			} `json:"content"`
		} `json:"messages"`
		Tools []map[string]json.RawMessage `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(data, &wire))
	assert.Contains(t, wire.Messages[1].Content[0].Tool.Definition, "cache_control")
	assert.NotContains(t, wire.Tools[3], "cache_control")
	require.Len(t, warnings, 1)
}

func TestBuildParams_InlineToolExplicitOptions(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			tool := inlineTestFunction("lookup")
			tool.Strict = new(true)
			tool.InputExamples = []provider.InputExample{{Input: json.RawMessage(`{}`)}}
			tool.ProviderOptions = provider.BuildProviderOptions(AnthropicToolOptions{EagerInputStreaming: new(true), DeferLoading: new(true), AllowedCallers: []string{"direct"}})
			p, _, warnings, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(tool)}}, stream)
			require.NoError(t, err)
			assert.Empty(t, warnings)
			definition := p.Messages[1].OfSystem.Content[0].OfToolAddition.Tool.OfToolDefinition.Definition
			data, err := json.Marshal(definition)
			require.NoError(t, err)
			assert.JSONEq(t, `{"name":"lookup","input_schema":{"type":"object","properties":{},"additionalProperties":false},"strict":true,"input_examples":[{}],"eager_input_streaming":true,"defer_loading":true,"allowed_callers":["direct"]}`, string(data))
		})
	}
}

func TestBuildParams_InlineToolChoiceAliasCollisions(t *testing.T) {
	for _, tc := range []struct {
		name, inlineName            string
		declaredFunction, wantError bool
	}{
		{name: "selected_provider_alias", inlineName: "search"},
		{name: "unselected_alias_same_native_name", inlineName: "other", wantError: true},
		{name: "function_name_collision", inlineName: "search", declaredFunction: true, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			declared := provider.Tool{Type: provider.ToolTypeProvider, Name: "search", ID: "anthropic.web_search_20250305"}
			inline := declared
			inline.Name = tc.inlineName
			if tc.declaredFunction {
				declared = inlineTestFunction("search")
			}
			_, _, _, _, err := buildParams("claude-sonnet-4-5", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello"), inlineTestMessage(inline)}, Tools: []provider.Tool{declared}, ToolChoice: &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "search"}, ResponseFormat: &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object","additionalProperties":true}`)}}, false)
			if tc.wantError {
				require.ErrorContains(t, err, "conflicts with tool choice")
			} else {
				require.NoError(t, err)
			}
		})
	}
}
