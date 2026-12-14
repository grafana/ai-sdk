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
					writeComputerToolsetResponse(w, stream, tc.member, tc.input)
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

func writeComputerToolsetResponse(w http.ResponseWriter, stream bool, member, input string) {
	const message = `{"id":"msg_member","type":"message","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":4,"output_tokens":12},"stop_reason":%s,"content":%s}`
	const block = `{"type":"tool_use","name":%q,"id":"member","toolset_name":"computer","caller":{"type":"direct"},"input":%s}`
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, message, `"tool_use"`, "["+fmt.Sprintf(block, member, input)+"]")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []string{
		`{"type":"message_start","message":` + fmt.Sprintf(message, "null", "[]") + `}`,
		`{"type":"content_block_start","index":0,"content_block":` + fmt.Sprintf(block, member, "{}") + `}`,
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input[:len(input)/2]),
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input[len(input)/2:]),
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	} {
		var frame struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(event), &frame)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame.Type, event)
	}
}
