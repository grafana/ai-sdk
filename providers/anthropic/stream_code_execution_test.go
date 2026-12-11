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

func TestStreamAdapter_CodeExecutionArgumentSplits(t *testing.T) {
	for _, tc := range []struct {
		name, tool, input, want string
	}{
		{"bash", "bash_code_execution", " \t{\n" + `"command":"echo \"hi\""}` + "\r\n", `{"type":"bash_code_execution","command":"echo \"hi\""}`},
		{"bash explicit type", "bash_code_execution", `{"command":"echo hi","type":null}`, `{"command":"echo hi","type":null}`},
		{"editor", "text_editor_code_execution", ` {"command":"view","path":"/tmp/\"x\\y\""}`, `{"type":"text_editor_code_execution","command":"view","path":"/tmp/\"x\\y\""}`},
		{"empty editor object", "text_editor_code_execution", " { \n } ", `{"type":"text_editor_code_execution"}`},
		{"programmatic", "code_execution", `{"code":"print(\"☃\")\n","n":9007199254740993}`, `{"type":"programmatic-tool-call","code":"print(\"☃\")\n","n":9007199254740993}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for split := range len(tc.input) + 1 {
				if split < len(tc.input) && tc.input[split]&0xc0 == 0x80 {
					continue
				}
				t.Run(fmt.Sprintf("byte_%d", split), func(t *testing.T) {
					deltas, stop, call := codeExecutionParts(t, tc.tool, "{}", tc.input[:split], tc.input[split:])
					assert.Empty(t, stop)
					assert.JSONEq(t, tc.want, call.Input)
					if tc.tool != "code_execution" || split == 0 || split >= len(`{"code":`) {
						assert.Equal(t, call.Input, strings.Join(deltas, ""))
					} else {
						assert.Equal(t, []string{tc.input[:split], tc.input[split:]}, deltas)
					}
					if tc.tool == "code_execution" {
						assert.Contains(t, call.Input, "9007199254740993")
					}
				})
			}
		})
	}
}

func TestStreamAdapter_CodeExecutionKnownSubtypePreview(t *testing.T) {
	a := &streamAdapter{blocks: make(map[int64]*blockState), serverToolCalls: make(map[string]string)}
	ch := make(chan provider.StreamPart, 8)
	require.NoError(t, a.handleEvent(unmarshalEvent(t, `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"exec","name":"bash_code_execution","input":{}}}`), ch))
	require.Len(t, ch, 1)
	require.Equal(t, provider.PartToolInputStart, (<-ch).Type)
	for _, tc := range []struct{ fragment, want string }{
		{`{`, ""},
		{`"command":`, `{"type": "bash_code_execution","command":`},
		{`"echo hi"}`, `"echo hi"}`},
	} {
		quoted, err := json.Marshal(tc.fragment)
		require.NoError(t, err)
		event := unmarshalEvent(t, fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, quoted))
		require.NoError(t, a.handleEvent(event, ch))
		if tc.want == "" {
			require.Empty(t, ch)
		} else {
			require.Len(t, ch, 1)
			assert.Equal(t, tc.want, (<-ch).Delta)
		}
	}
}

func TestStreamAdapter_CodeExecutionPreviewAndCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, tool, initial, final string
		fragments, deltas          []string
		stop                       string
	}{
		{"late code", "code_execution", "{}", `{"type": "programmatic-tool-call","extra":{"type":null},"n":9007199254740993,"code":"x"}`,
			[]string{`{"extra":{"type":null},"n":9007199254740993`, `,"code":"x"}`}, nil, ""},
		{"escaped key", "code_execution", "{}", `{"type": "programmatic-tool-call","co\u0064e":"x"}`,
			[]string{`{"co\u00`, `64e":"x"}`}, nil, ""},
		{"nested code only", "code_execution", "{}", `{"nested":{"code":"x"}}`, []string{`{"nested":{"code":"x"}}`}, nil, ""},
		{"explicit null", "code_execution", "{}", `{"other":0,"code":"x","type":null}`,
			[]string{`{"other":0,`, `"code":"x","type":null}`}, nil, ""},
		{"explicit null overrides early tag", "code_execution", "{}", `{"type": "programmatic-tool-call","code":"x","type":null}`,
			[]string{`{"code":`, `"x","type":null}`}, []string{`{"type": "programmatic-tool-call","code":`, `"x","type":null}`}, ""},
		{"malformed after early tag", "code_execution", "{}", `{"type": "programmatic-tool-call","code":"unfinished`,
			[]string{`{"code":`, `"unfinished`}, []string{`{"type": "programmatic-tool-call","code":`, `"unfinished`}, ""},
		{"trailing document", "code_execution", "{}", `{"other":0,"code":"x"} {}`, []string{`{"other":0,"code":"x"}`, ` {}`}, nil, ""},
		{"prepopulated", "code_execution", `{"code":"x", "a":9007199254740993}`, `{"type": "programmatic-tool-call","code":"x", "a":9007199254740993}`,
			nil, []string{`{"type": "programmatic-tool-call","code":"x", "a":9007199254740993}`}, ""},
		{"incomplete subtype", "bash_code_execution", "{}", " { ", []string{" { "}, []string{}, " { "},
		{"empty start", "bash_code_execution", "{}", `{"type": "bash_code_execution"}`, nil, nil, `{"type": "bash_code_execution"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deltas, stop, call := codeExecutionParts(t, tc.tool, tc.initial, tc.fragments...)
			want := tc.deltas
			if want == nil {
				want = tc.fragments
			}
			if len(want) == 0 {
				assert.Empty(t, deltas)
			} else {
				assert.Equal(t, want, deltas, "preview deltas before block stop")
			}
			assert.Equal(t, tc.stop, stop)
			assert.Equal(t, tc.final, call.Input)
			if tc.name == "explicit null overrides early tag" {
				assert.JSONEq(t, `{"code":"x","type":null}`, call.Input)
			}
		})
	}
}

func codeExecutionParts(t *testing.T, tool, initial string, fragments ...string) ([]string, string, provider.StreamPart) {
	t.Helper()
	mapping := newToolNameMapping([]provider.Tool{{Type: provider.ToolTypeProvider, ID: "anthropic.code_execution_20250825", Name: "execute"}})
	a := &streamAdapter{blocks: make(map[int64]*blockState), serverToolCalls: make(map[string]string), mapping: mapping, markCodeExecutionDynamic: true}
	ch := make(chan provider.StreamPart, 16)
	emit := func(raw string) {
		t.Helper()
		require.NoError(t, a.handleEvent(unmarshalEvent(t, raw), ch))
	}
	emit(fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"exec","name":%q,"input":%s}}`, tool, initial))
	require.NotEmpty(t, ch)
	start := <-ch
	assert.Equal(t, provider.PartToolInputStart, start.Type)
	assert.Equal(t, "exec", start.ID)
	assert.Equal(t, "execute", start.ToolName)
	assert.True(t, start.ProviderExecuted)
	assert.Equal(t, ptrBool(true), start.Dynamic)
	var previews []string
	readDelta := func() string {
		t.Helper()
		p := <-ch
		require.Equal(t, provider.PartToolInputDelta, p.Type)
		assert.Equal(t, "exec", p.ID)
		return p.Delta
	}
	if len(ch) != 0 {
		previews = append(previews, readDelta())
	}
	for _, fragment := range fragments {
		quoted, err := json.Marshal(fragment)
		require.NoError(t, err)
		emit(fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, quoted))
		if tool == "code_execution" && fragment != "" {
			require.Len(t, ch, 1, "generic fragments must be delivered on arrival")
		}
		if len(ch) != 0 {
			previews = append(previews, readDelta())
		}
	}
	emit(`{"type":"content_block_stop","index":0}`)
	var stop string
	if len(ch) == 3 {
		stop = readDelta()
	}
	require.Len(t, ch, 2)
	end, call := <-ch, <-ch
	assert.Equal(t, provider.PartToolInputEnd, end.Type)
	assert.Equal(t, "exec", end.ID)
	assert.Equal(t, provider.PartToolCall, call.Type)
	assert.Equal(t, "exec", call.ToolCallID)
	assert.Equal(t, "execute", call.ToolName)
	assert.True(t, call.ProviderExecuted)
	assert.Equal(t, ptrBool(true), call.Dynamic)
	return previews, stop, call
}
