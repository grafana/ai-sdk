package anthropic

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamAdapter_CodeExecutionProgressiveInput(t *testing.T) {
	for _, tc := range []struct {
		name, tool, initial, want string
		fragments, beforeStop     []string
	}{
		{
			name:       "late code streams non-code member",
			tool:       "code_execution",
			initial:    "{}",
			fragments:  []string{`{"a":9007199254740993`, `,"code":"print(1)"}`},
			beforeStop: []string{`{"a":9007199254740993`, `,"code":"print(1)"`},
			want:       `{"a":9007199254740993,"code":"print(1)","type": "programmatic-tool-call"}`,
		},
		{
			name:       "prepopulated code preserves order and bytes",
			tool:       "code_execution",
			initial:    `{"code":"print(1)", "a":9007199254740993}`,
			beforeStop: []string{`{"type": "programmatic-tool-call","code":"print(1)", "a":9007199254740993}`},
			want:       `{"type": "programmatic-tool-call","code":"print(1)", "a":9007199254740993}`,
		},
		{
			name:       "empty start placeholder at stop",
			tool:       "bash_code_execution",
			initial:    "{}",
			fragments:  []string{""},
			beforeStop: []string{""},
			want:       `{"type": "bash_code_execution"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &streamAdapter{blocks: make(map[int64]*blockState), serverToolCalls: make(map[string]string)}
			ch := make(chan provider.StreamPart, 12)
			emit := func(raw string) {
				t.Helper()
				require.NoError(t, a.handleEvent(unmarshalEvent(t, raw), ch))
			}
			emit(fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"exec","name":%q,"input":%s}}`, tc.tool, tc.initial))
			require.NotEmpty(t, ch)
			require.Equal(t, provider.PartToolInputStart, (<-ch).Type)
			emitFragment := func(fragment string) {
				t.Helper()
				quoted, err := json.Marshal(fragment)
				require.NoError(t, err)
				emit(fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, quoted))
			}
			var deltas string
			for i, want := range tc.beforeStop {
				if len(tc.fragments) != 0 {
					emitFragment(tc.fragments[i])
				}
				if want == "" {
					require.Empty(t, ch)
					continue
				}
				require.Len(t, ch, 1)
				p := <-ch
				assert.Equal(t, provider.PartToolInputDelta, p.Type)
				assert.Equal(t, want, p.Delta)
				deltas += p.Delta
			}
			emit(`{"type":"content_block_stop","index":0}`)
			close(ch)
			var final provider.StreamPart
			for p := range ch {
				if p.Type == provider.PartToolInputDelta {
					deltas += p.Delta
				}
				if p.Type == provider.PartToolCall {
					final = p
				}
			}
			require.Equal(t, provider.PartToolCall, final.Type)
			assert.Equal(t, tc.want, final.Input)
			assert.Equal(t, final.Input, deltas)
		})
	}
}

func TestStreamAdapter_CodeExecutionArgumentSplits(t *testing.T) {
	for _, tc := range []struct {
		name, tool, input, want string
	}{
		{"bash", "bash_code_execution", " \t{\n" + `"command":"echo \"hi\""}` + "\r\n", `{"type":"bash_code_execution","command":"echo \"hi\""}`},
		{"bash explicit type", "bash_code_execution", `{"command":"echo hi","type":null}`, `{"command":"echo hi","type":null}`},
		{"editor", "text_editor_code_execution", ` {"command":"view","path":"/tmp/\"x\\y\""}`, `{"type":"text_editor_code_execution","command":"view","path":"/tmp/\"x\\y\""}`},
		{"empty editor object", "text_editor_code_execution", " { \n } ", `{"type":"text_editor_code_execution"}`},
		{"programmatic", "code_execution", `{"code" : "print(\"☃\")\n","n":9007199254740993}`, `{"type":"programmatic-tool-call","code":"print(\"☃\")\n","n":9007199254740993}`},
		{"programmatic late code", "code_execution", " \t" + `{"extra":{"type":"nested"},"co\u0064e":"print(1)"}` + " \n", `{"type":"programmatic-tool-call","extra":{"type":"nested"},"code":"print(1)"}`},
		{"programmatic late type", "code_execution", `{"code":"print(1)","type":null}`, `{"code":"print(1)","type":null}`},
		{"generic without code", "code_execution", `{"nested":{"code":"not top-level"}}`, `{"nested":{"code":"not top-level"}}`},
		{"malformed", "code_execution", `{"extra":"unfinished`, ""},
		{"malformed with early default", "code_execution", `{"code":"unfinished`, ""},
		{"trailing document", "code_execution", `{"first":0,"code":"ok"} {}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapping := newToolNameMapping([]provider.Tool{{Type: provider.ToolTypeProvider, ID: "anthropic.code_execution_20250825", Name: "execute"}})
			for split := range len(tc.input) + 1 {
				if split < len(tc.input) && tc.input[split]&0xc0 == 0x80 {
					continue
				}
				t.Run(fmt.Sprintf("byte_%d", split), func(t *testing.T) {
					a := &streamAdapter{blocks: make(map[int64]*blockState), mapping: mapping, serverToolCalls: make(map[string]string), markCodeExecutionDynamic: true}
					ch := make(chan provider.StreamPart, 16)
					emit := func(raw string) {
						t.Helper()
						require.NoError(t, a.handleEvent(unmarshalEvent(t, raw), ch))
					}
					emit(fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"exec","name":%q,"input":{}}}`, tc.tool))
					start := <-ch
					require.Equal(t, provider.PartToolInputStart, start.Type)
					assert.Equal(t, "execute", start.ToolName)
					assert.Equal(t, "exec", start.ID)
					assert.True(t, start.ProviderExecuted)
					assert.Equal(t, ptrBool(true), start.Dynamic)

					for _, fragment := range []string{tc.input[:split], tc.input[split:]} {
						quoted, err := json.Marshal(fragment)
						require.NoError(t, err)
						emit(fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, quoted))
					}
					if tc.want != `{"type":"text_editor_code_execution"}` {
						assert.Positive(t, len(ch), "must emit input before stop")
					}
					emit(`{"type":"content_block_stop","index":0}`)
					close(ch)
					var parts []provider.StreamPart
					for p := range ch {
						parts = append(parts, p)
					}
					require.GreaterOrEqual(t, len(parts), 3)
					var deltas strings.Builder
					for _, p := range parts[:len(parts)-2] {
						require.Equal(t, provider.PartToolInputDelta, p.Type)
						assert.Equal(t, "exec", p.ID)
						assert.NotEmpty(t, p.Delta)
						deltas.WriteString(p.Delta)
					}
					end, call := parts[len(parts)-2], parts[len(parts)-1]
					require.Equal(t, provider.PartToolInputEnd, end.Type)
					assert.Equal(t, "exec", end.ID)
					require.Equal(t, provider.PartToolCall, call.Type)
					assert.Equal(t, "exec", call.ToolCallID)
					assert.Equal(t, "execute", call.ToolName)
					assert.True(t, call.ProviderExecuted)
					assert.Equal(t, ptrBool(true), call.Dynamic)
					assert.Equal(t, call.Input, deltas.String())
					if tc.want == "" {
						assert.Equal(t, tc.input, strings.Replace(call.Input, `"type": "programmatic-tool-call",`, "", 1))
						assert.False(t, json.Valid([]byte(call.Input)))
					} else {
						assert.JSONEq(t, tc.want, call.Input)
						if strings.Contains(tc.input, `9007199254740993`) {
							assert.Contains(t, call.Input, `9007199254740993`)
						}
					}
				})
			}
		})
	}
}
