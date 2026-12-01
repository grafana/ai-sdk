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
	const input = `{"line\u2028\\u2028":"paragraph\u2029\\u2029"}`
	const wantText = `{"line` + "\u2028" + `\\u2028":"paragraph` + "\u2029" + `\\u2029"}`
	const body = `{"output":{"message":{"role":"assistant","content":[{"toolUse":{"toolUseId":"call-1","name":"json","input":` + input + `}}]}},"stopReason":"tool_use","usage":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}`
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
	assert.Equal(t, wantText, result.Content[0].Text)

	var decoded map[string]string
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &decoded))
	assert.Equal(t, map[string]string{"line\u2028\\u2028": "paragraph\u2029\\u2029"}, decoded)
}
