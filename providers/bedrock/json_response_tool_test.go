package bedrock

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoGenerate_JSONResponseToolText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		text  string
	}{
		{
			name:  "separators in names and values",
			input: `{"line\u2028":"a\u2028b","paragraph` + "\u2029" + `":"c` + "\u2029" + `d"}`,
			text:  `{"line` + "\u2028" + `":"a` + "\u2028" + `b","paragraph` + "\u2029" + `":"c` + "\u2029" + `d"}`,
		},
		{
			name:  "literal backslash sequences alongside separators",
			input: `{"\u2028":"real","\\u2028":{"items":["\\u2028","\\\\u2029","\\\u2029\\u2028\"\t<>&"]}}`,
			text:  `{"` + "\u2028" + `":"real","\\u2028":{"items":["\\u2028","\\\\u2029","\\` + "\u2029" + `\\u2028\"\t<>&"]}}`,
		},
		{
			name:  "nested ordering and numbers",
			input: `{"z":[{"4294967295":0,"01":1,"4294967294":2,"dup":"first","2":3,"1":4,"tail":-0,"\u0064up":"last"}],"n":[1e-7,1e-6,1e20,1e21,9007199254740993]}`,
			text:  `{"z":[{"1":4,"2":3,"4294967294":2,"4294967295":0,"01":1,"dup":"last","tail":0}],"n":[1e-7,0.000001,100000000000000000000,1e+21,9007199254740992]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"output":{"message":{"role":"assistant","content":[{"toolUse":{"toolUseId":"call-1","name":"json","input":` + tc.input + `}}]}},"stopReason":"tool_use","usage":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}`
			lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, err := io.WriteString(w, body)
				assert.NoError(t, err)
			}))
			result, err := lm.DoGenerate(t.Context(), provider.CallOptions{
				Prompt:         []provider.Message{provider.UserText("hi")},
				ResponseFormat: &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object"}`)},
				ProviderOptions: provider.BuildProviderOptions(BedrockOptions{
					StructuredOutputMode: StructuredOutputModeJSONTool,
				}),
			})
			require.NoError(t, err)
			assert.Equal(t, provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "tool_use"}, result.FinishReason)
			require.Len(t, result.Content, 1)
			assert.Equal(t, provider.ContentText, result.Content[0].Type)
			assert.Equal(t, tc.text, result.Content[0].Text)

			var want, got any
			require.NoError(t, json.Unmarshal([]byte(tc.input), &want))
			require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &got))
			assert.Equal(t, want, got)
		})
	}
}
