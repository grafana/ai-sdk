package anthropic

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModel_SystemMessageCache(t *testing.T) {
	addition := ToolChange{Type: ToolAddition, ToolName: "forecast"}
	removal := ToolChange{Type: ToolRemoval, ToolName: "weather"}
	cases := []struct {
		name         string
		text         string
		changes      []ToolChange
		ttl          string
		options      provider.ProviderOptions
		vertex       bool
		topLevel     bool
		wantContent  string
		warningCount int
	}{
		{name: "last removal", changes: []ToolChange{addition, removal}, wantContent: `[{"type":"tool_addition","tool":{"type":"tool_reference","name":"forecast"}},{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"},"cache_control":{"type":"ephemeral"}}]`},
		{name: "last addition TTL", changes: []ToolChange{removal, addition}, ttl: "1h", wantContent: `[{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"}},{"type":"tool_addition","tool":{"type":"tool_reference","name":"forecast"},"cache_control":{"type":"ephemeral","ttl":"1h"}}]`},
		{name: "text owns marker", text: "tools changed", changes: []ToolChange{removal}, ttl: "5m", wantContent: `[{"type":"text","text":"tools changed","cache_control":{"type":"ephemeral","ttl":"5m"}},{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"}}]`},
		{name: "nil option hoists", text: "be concise", topLevel: true, wantContent: `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`},
		{name: "typed false hoists", text: "be concise", topLevel: true, options: provider.BuildProviderOptions(AnthropicOptions{MidConversationSystemMessages: new(false)}), wantContent: `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`},
		{name: "typed true keeps order", text: "be concise", options: provider.BuildProviderOptions(AnthropicOptions{MidConversationSystemMessages: new(true)}), wantContent: `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`},
		{name: "raw true keeps order", text: "be concise", options: makeProviderOpts(`{"midConversationSystemMessages":true}`), wantContent: `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`},
		{name: "Vertex keeps text order", text: "be concise", vertex: true, options: makeProviderOpts(`{"midConversationSystemMessages":true}`), wantContent: `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`},
		{name: "Vertex ignores tool-only marker", changes: []ToolChange{removal}, vertex: true, options: makeProviderOpts(`{"midConversationSystemMessages":true}`), warningCount: 1},
	}
	for _, stream := range []bool{false, true} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				var body map[string]json.RawMessage
				var beta string
				calls := 0
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						return nil, err
					}
					beta = r.Header.Get("anthropic-beta")
					contentType := "application/json"
					response := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":0}}`
					if stream {
						contentType = "text/event-stream"
						response = transportSSE([]string{`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`, `{"type":"message_stop"}`})
					}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(response))}, nil
				})}
				m := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0))).(*model)
				if tc.vertex {
					m.capabilities = vertexProviderCapabilities
				}
				msg := provider.NewSystemMessage(tc.text)
				msg.ProviderOptions = provider.BuildProviderOptions(AnthropicSystemMessageOptions{CacheControl: &CacheControlType{Type: "ephemeral", TTL: tc.ttl}, ToolChanges: tc.changes})
				opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi"), msg}, ProviderOptions: tc.options, MaxOutputTokens: new(64)}
				before, err := json.Marshal(opts)
				require.NoError(t, err)
				var warnings []provider.Warning
				if stream {
					r, err := m.DoStream(t.Context(), opts)
					require.NoError(t, err)
					for part := range r.Stream {
						warnings = append(warnings, part.Warnings...)
						assert.NotEqual(t, provider.PartError, part.Type)
					}
				} else {
					r, err := m.DoGenerate(t.Context(), opts)
					require.NoError(t, err)
					warnings = r.Warnings
				}
				assert.Equal(t, 1, calls)
				assert.Len(t, warnings, tc.warningCount)
				var messages []struct {
					Role    string
					Content json.RawMessage
				}
				require.NoError(t, json.Unmarshal(body["messages"], &messages))
				require.NotEmpty(t, messages)
				assert.Equal(t, "user", messages[0].Role)
				if tc.topLevel {
					require.Len(t, messages, 1)
					assert.JSONEq(t, tc.wantContent, string(body["system"]))
				} else {
					assert.NotContains(t, body, "system")
					if tc.wantContent == "" {
						assert.Len(t, messages, 1)
					} else {
						require.Len(t, messages, 2)
						assert.Equal(t, "system", messages[1].Role)
						assert.JSONEq(t, tc.wantContent, string(messages[1].Content))
					}
				}
				wantBeta := !tc.topLevel && tc.wantContent != ""
				assert.Equal(t, wantBeta, strings.Contains(beta, string(midConversationSystemBeta)))
				assert.LessOrEqual(t, strings.Count(beta, string(midConversationSystemBeta)), 1)
				after, err := json.Marshal(opts)
				require.NoError(t, err)
				assert.JSONEq(t, string(before), string(after))
			})
		}
	}
}

func TestBuildParams_SystemMessageCacheBudget(t *testing.T) {
	for _, vertex := range []bool{false, true} {
		for _, count := range []int{3, 4} {
			t.Run(fmt.Sprintf("vertex=%t/previous=%d", vertex, count), func(t *testing.T) {
				var prompt []provider.Message
				for range count {
					msg := provider.NewSystemMessage("cached")
					msg.ProviderOptions = provider.BuildProviderOptions(CacheControl("ephemeral"))
					prompt = append(prompt, msg)
				}
				msg := provider.NewSystemMessage("")
				msg.ProviderOptions = provider.BuildProviderOptions(AnthropicSystemMessageOptions{CacheControl: &CacheControlType{Type: "ephemeral"}, ToolChanges: []ToolChange{{Type: ToolRemoval, ToolName: "weather"}}})
				prompt = append(prompt, provider.UserText("hi"), msg)
				caps := directProviderCapabilities
				if vertex {
					caps = vertexProviderCapabilities
				}
				p, _, warnings, _, err := buildParamsWithCapabilities("claude-sonnet-4-6", provider.CallOptions{Prompt: prompt}, false, caps)
				require.NoError(t, err)
				if vertex {
					require.Len(t, warnings, 1)
					assert.Equal(t, "providerOptions.anthropic.toolChanges", warnings[0].Feature)
					require.Len(t, p.Messages, 1)
					return
				}
				require.Len(t, p.Messages, 2)
				data, err := json.Marshal(p.Messages[1])
				require.NoError(t, err)
				if count == 4 {
					require.Len(t, warnings, 1)
					assert.Contains(t, warnings[0].Details, "maximum of 4")
					assert.NotContains(t, string(data), "cache_control")
				} else {
					assert.Empty(t, warnings)
					assert.Contains(t, string(data), "cache_control")
				}
			})
		}
	}
}

func TestBuildParams_ConsecutiveSystemCacheMarkers(t *testing.T) {
	msg := provider.NewSystemMessage("")
	msg.ProviderOptions = provider.BuildProviderOptions(AnthropicSystemMessageOptions{CacheControl: &CacheControlType{Type: "ephemeral"}, ToolChanges: []ToolChange{{Type: ToolRemoval, ToolName: "weather"}}})
	p, _, warnings, _, err := buildParams("claude-sonnet-4-6", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi"), msg, msg}}, false)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	require.Len(t, p.Messages, 2)
	data, err := json.Marshal(p.Messages[1])
	require.NoError(t, err)
	assert.JSONEq(t, `{"role":"system","content":[{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"},"cache_control":{"type":"ephemeral"}},{"type":"tool_removal","tool":{"type":"tool_reference","name":"weather"},"cache_control":{"type":"ephemeral"}}]}`, string(data))
}

func TestBuildParams_MidConversationSystemInitialBlock(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, caps := range []providerCapabilities{directProviderCapabilities, vertexProviderCapabilities} {
			p, _, warnings, _, err := buildParamsWithCapabilities("claude-sonnet-4-6", provider.CallOptions{Prompt: []provider.Message{provider.NewSystemMessage("initial"), provider.UserText("hi")}, ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{MidConversationSystemMessages: new(true)})}, stream, caps)
			require.NoError(t, err)
			assert.Empty(t, warnings)
			require.Len(t, p.System, 1)
			assert.Equal(t, "initial", p.System[0].Text)
			require.Len(t, p.Messages, 1)
			assert.NotContains(t, p.Betas, midConversationSystemBeta)
		}
	}
}
