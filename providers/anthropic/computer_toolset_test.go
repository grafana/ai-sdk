package anthropic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputerToolset_MemberResponses(t *testing.T) {
	tool := provider.Tool{
		Type: provider.ToolTypeProvider, Name: "desktop", ID: "anthropic.computer_toolset_20260801",
		Args: map[string]json.RawMessage{"configs": json.RawMessage(`{"zoom":{"enabled":false},"wait":{"deferLoading":true}}`)},
	}
	otherTool := provider.Tool{Type: provider.ToolTypeFunction, Name: "other", InputSchema: json.RawMessage(`{"type":"object"}`)}
	for _, tc := range []struct {
		name, member, input, err string
		tools                    []provider.Tool
		choice                   *provider.ToolChoice
	}{
		{name: "valid", member: "screenshot", input: `{"action":"wait"}`, tools: []provider.Tool{tool}},
		{name: "disabled", member: "zoom", input: `{}`, tools: []provider.Tool{tool}, err: "unavailable toolset member"},
		{name: "unknown", member: "unknown", input: `{}`, tools: []provider.Tool{tool}, err: "unavailable toolset member"},
		{name: "undeclared", member: "screenshot", input: `{}`, err: "unavailable toolset member"},
		{name: "filtered", member: "screenshot", input: `{}`, tools: []provider.Tool{tool, otherTool}, choice: &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "other"}, err: "unavailable toolset member"},
		{name: "non-object", member: "screenshot", input: `[]`, tools: []provider.Tool{tool}, err: "expected an object"},
		{name: "null", member: "screenshot", input: `null`, tools: []provider.Tool{tool}, err: "expected an object"},
		{name: "malformed-stream-input", member: "screenshot", input: `{"oops":`, tools: []provider.Tool{tool}, err: "invalid toolset member input"},
	} {
		for _, stream := range []bool{false, true} {
			if !stream && !json.Valid([]byte(tc.input)) {
				continue
			}
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				requests := make(chan http.Header, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests <- r.Header.Clone()
					writeComputerToolsetResponse(w, stream, tc.member, tc.input, `"computer"`, false)
				}))
				defer server.Close()
				model := New("test-key", "claude-opus-5-5", WithRequestOptions(option.WithBaseURL(server.URL), option.WithMaxRetries(0)))
				maxTokens := 64
				opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("Look")}, Tools: tc.tools, ToolChoice: tc.choice, MaxOutputTokens: &maxTokens}
				var request json.RawMessage
				if !stream {
					res, err := model.DoGenerate(t.Context(), opts)
					if tc.err != "" {
						require.ErrorContains(t, err, tc.err)
						return
					}
					require.NoError(t, err)
					request = res.Request.Body
					require.Len(t, res.Content, 1)
					call := res.Content[0]
					assert.Equal(t, provider.ContentToolCall, call.Type)
					assert.Equal(t, "desktop", call.ToolName)
					assert.False(t, call.ProviderExecuted)
					input, err := json.Marshal(call.Input)
					require.NoError(t, err)
					assert.JSONEq(t, `{"action":"screenshot"}`, string(input))
					assertToolsetMetadata(t, call.ProviderMetadata)
				} else {
					res, err := model.DoStream(t.Context(), opts)
					require.NoError(t, err)
					request = res.Request.Body
					var parts []provider.StreamPart
					var streamErr error
					for part := range res.Stream {
						switch part.Type {
						case provider.PartError:
							streamErr = part.APICallError
						case provider.PartToolInputStart, provider.PartToolInputDelta, provider.PartToolInputEnd, provider.PartToolCall:
							parts = append(parts, part)
						}
					}
					if tc.err != "" {
						require.ErrorContains(t, streamErr, tc.err)
						for _, part := range parts {
							assert.Equal(t, provider.PartToolInputStart, part.Type)
						}
						return
					}
					require.NoError(t, streamErr)
					require.Len(t, parts, 4)
					assert.Equal(t, provider.PartToolInputStart, parts[0].Type)
					assert.Equal(t, "desktop", parts[0].ToolName)
					assert.Equal(t, provider.PartToolInputDelta, parts[1].Type)
					assert.JSONEq(t, `{"action":"screenshot"}`, parts[1].Delta)
					assert.Equal(t, provider.PartToolInputEnd, parts[2].Type)
					call := parts[3]
					assert.Equal(t, provider.PartToolCall, call.Type)
					assert.Equal(t, "member", call.ToolCallID)
					assert.Equal(t, "desktop", call.ToolName)
					assert.False(t, call.ProviderExecuted)
					assert.JSONEq(t, `{"action":"screenshot"}`, call.Input)
					assertToolsetMetadata(t, call.ProviderMetadata)
				}
				headers := <-requests
				assert.Equal(t, "test-key", headers.Get("x-api-key"))
				assert.Empty(t, headers.Get("anthropic-beta"))
				var body map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(request, &body))
				assert.JSONEq(t, `[{"type":"computer_toolset_20260801","configs":{"zoom":{"enabled":false},"wait":{"defer_loading":true}}}]`, string(body["tools"]))
			})
		}
	}
}

func TestComputerToolset_ResponseDiscriminator(t *testing.T) {
	for _, tc := range []struct {
		name, member, field, input, toolName, wantInput, wantError string
		stream, prepopulated                                       bool
	}{
		{name: "unary malformed", member: "screenshot", field: "42", input: "{}", wantError: "toolset_name must be a string"},
		{name: "stream malformed", member: "screenshot", field: "42", input: "{}", wantError: "toolset_name must be a string", stream: true},
		{name: "prepopulated member", member: "screenshot", field: `"computer"`, input: `{"action":"wait"}`, toolName: "desktop", wantInput: `{"action":"screenshot"}`, stream: true, prepopulated: true},
		{name: "prepopulated disabled", member: "zoom", field: `"computer"`, input: "{}", wantError: "unavailable toolset member", stream: true, prepopulated: true},
		{name: "prepopulated malformed", member: "screenshot", field: `{}`, input: "{}", wantError: "toolset_name must be a string", stream: true, prepopulated: true},
		{name: "prepopulated ordinary", member: "ordinary", field: "null", input: `{ "answer" : "ok" }`, toolName: "ordinary", wantInput: `{"answer":"ok"}`, stream: true, prepopulated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeComputerToolsetResponse(w, tc.stream, tc.member, tc.input, tc.field, tc.prepopulated)
			}))
			defer server.Close()
			model := New("test-key", "claude-opus-5-5", WithRequestOptions(option.WithBaseURL(server.URL), option.WithMaxRetries(0)))
			opts := provider.CallOptions{MaxOutputTokens: new(64), Tools: []provider.Tool{{
				Type: provider.ToolTypeProvider, ID: computerToolsetID, Name: "desktop",
				Args: map[string]json.RawMessage{"configs": json.RawMessage(`{"zoom":{"enabled":false}}`)},
			}}}
			if !tc.stream {
				_, err := model.DoGenerate(t.Context(), opts)
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			res, err := model.DoStream(t.Context(), opts)
			require.NoError(t, err)
			var calls []provider.StreamPart
			var delta string
			var streamErr error
			for part := range res.Stream {
				switch part.Type {
				case provider.PartToolCall:
					calls = append(calls, part)
				case provider.PartToolInputDelta:
					delta += part.Delta
				case provider.PartError:
					streamErr = part.APICallError
				}
			}
			if tc.wantError != "" {
				require.ErrorContains(t, streamErr, tc.wantError)
				assert.Empty(t, calls)
				assert.Empty(t, delta)
				return
			}
			require.NoError(t, streamErr)
			require.Len(t, calls, 1)
			assert.Equal(t, tc.toolName, calls[0].ToolName)
			assert.Equal(t, tc.wantInput, calls[0].Input)
			assert.Equal(t, tc.wantInput, delta)
		})
	}
}

func TestComputerToolset_DuplicateDeclarations(t *testing.T) {
	opts := provider.CallOptions{Tools: []provider.Tool{
		{Type: provider.ToolTypeProvider, ID: computerToolsetID, Name: "desktopA"},
		{Type: provider.ToolTypeProvider, ID: computerToolsetID, Name: "desktopB"},
	}, ToolChoice: &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "desktopA"},
		ResponseFormat: &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object"}`)},
	}
	for _, stream := range []bool{false, true} {
		_, _, _, _, err := buildParams("claude-opus-5-5", opts, stream)
		require.ErrorContains(t, err, "only one computer toolset")
	}
}

func TestComputerToolset_VertexRequestProjection(t *testing.T) {
	params, _, warnings, _, err := buildParamsWithCapabilities("claude-opus-5-5", provider.CallOptions{
		Tools: []provider.Tool{{Type: provider.ToolTypeProvider, ID: computerToolsetID, Name: "desktop"}},
	}, true, vertexProviderCapabilities)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	wire, err := json.Marshal(params.Tools)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"computer_toolset_20260801"}]`, string(wire))
}

func TestComputerToolset_Replay(t *testing.T) {
	for _, fromMetadata := range []bool{false, true} {
		t.Run(fmt.Sprintf("metadata=%t", fromMetadata), func(t *testing.T) {
			call := provider.ToolCallPart("member", "desktop", json.RawMessage(`{"action":"screenshot"}`))
			result := provider.ToolResultPart("member", "desktop", &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "captured"})
			var tools []provider.Tool
			if fromMetadata {
				call.ProviderOptions = provider.ProviderOptions{"anthropic": provider.RawProviderOption{Key: "anthropic", Raw: json.RawMessage(`{"toolsetName":"computer"}`)}}
				result.ProviderOptions = call.ProviderOptions
			} else {
				tools = []provider.Tool{{Type: provider.ToolTypeProvider, Name: "desktop", ID: "anthropic.computer_toolset_20260801"}}
			}
			p, _, warnings, _, err := buildParams("claude-opus-5-5", provider.CallOptions{
				Prompt: []provider.Message{
					provider.UserText("Look"),
					{Role: provider.RoleAssistant, Content: []provider.ContentPart{call}},
					{Role: provider.RoleTool, Content: []provider.ContentPart{result}},
				}, Tools: tools,
			}, false)
			require.NoError(t, err)
			assert.Empty(t, warnings)
			wire, err := json.Marshal(p.Messages)
			require.NoError(t, err)
			assert.JSONEq(t, `[
				{"role":"user","content":[{"type":"text","text":"Look"}]},
				{"role":"assistant","content":[{"type":"tool_use","toolset_name":"computer","name":"screenshot","id":"member","input":{"action":"screenshot"}}]},
				{"role":"user","content":[{"type":"tool_result","toolset_name":"computer","tool_use_id":"member","content":[{"type":"text","text":"captured"}]}]}
			]`, string(wire))
		})
	}
}

func assertToolsetMetadata(t *testing.T, meta provider.ProviderMetadata) {
	t.Helper()
	assert.JSONEq(t, `{"toolsetName":"computer","caller":{"type":"direct"}}`, string(meta["anthropic"]))
}

func writeComputerToolsetResponse(w http.ResponseWriter, stream bool, member, input, toolsetField string, prepopulated bool) {
	const message = `{"id":"msg_member","type":"message","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":4,"output_tokens":12},"stop_reason":%s,"content":%s}`
	const block = `{"type":"tool_use","name":%q,"id":"member","toolset_name":%s,"caller":{"type":"direct"},"input":%s}`
	memberContent := "[" + fmt.Sprintf(block, member, toolsetField, input) + "]"
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, message, `"tool_use"`, memberContent)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	content := "[]"
	if prepopulated {
		content = memberContent
	}
	events := []string{`{"type":"message_start","message":` + fmt.Sprintf(message, "null", content) + `}`}
	if !prepopulated {
		events = append(events,
			`{"type":"content_block_start","index":0,"content_block":`+fmt.Sprintf(block, member, toolsetField, "{}")+`}`,
			fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input[:len(input)/2]),
			fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input[len(input)/2:]),
			`{"type":"content_block_stop","index":0}`,
		)
	}
	events = append(events,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	)
	for _, event := range events {
		var frame struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(event), &frame)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame.Type, event)
	}
}
