package openai

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildParams_TextFormatUpdate(t *testing.T) {
	msg := provider.NewSystemMessage("")
	msg.ProviderOptions = provider.ProviderOptions{"openai": provider.RawProviderOption{Raw: json.RawMessage(`{"textFormatUpdate":{"type":"text"}}`)}}
	body, warnings := buildBody(t, "gpt-6", provider.CallOptions{Prompt: []provider.Message{provider.UserText("before"), msg, provider.UserText("after")}})
	assert.Empty(t, warnings)
	encoded, err := json.Marshal(body["input"].([]any)[1])
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"configuration_update","text":{"format":{"type":"text"}}}`, string(encoded))
}

func TestBuildParams_StableTextFormatAndCacheComparison(t *testing.T) {
	body, _ := buildBody(t, "gpt-6", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, ResponseFormat: &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object"}`)}, ProviderOptions: provider.ProviderOptions{"openai": provider.RawProviderOption{Raw: json.RawMessage(`{"textFormat":{"type":"text"},"promptCacheOptions":{"mode":"explicit","comparisonResponseId":"resp_old"}}`)}}})
	encoded, err := json.Marshal(body["text"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"format":{"type":"text"}}`, string(encoded))
	encoded, err = json.Marshal(body["prompt_cache_options"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"mode":"explicit","comparison_response_id":"resp_old"}`, string(encoded))
}

func TestBuildParams_TextFormatUpdateNamespace(t *testing.T) {
	format := &OpenAIResponsesTextFormat{Type: OpenAIResponsesTextFormatText}
	for _, tc := range []struct {
		name       string
		active     json.RawMessage
		fallback   bool
		wantUpdate bool
	}{
		{"active", json.RawMessage(`{"textFormatUpdate":{"type":"text"}}`), false, true},
		{"fallback", nil, true, true},
		{"null-fallback", json.RawMessage(`null`), true, true},
		{"empty-suppresses-fallback", json.RawMessage(`{}`), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := provider.NewSystemMessage("")
			msg.ProviderOptions = provider.ProviderOptions{}
			if tc.active != nil {
				msg.ProviderOptions["azure"] = provider.RawProviderOption{Raw: tc.active}
			}
			if tc.fallback {
				msg.ProviderOptions["openai"] = OpenAIPartOptions{TextFormatUpdate: format}
			}
			before, err := json.Marshal(msg)
			require.NoError(t, err)
			params, _, _, err := buildParamsForProvider("gpt-6", provider.CallOptions{Prompt: []provider.Message{msg, provider.UserText("hi")}}, "azure")
			require.NoError(t, err)
			assert.Equal(t, tc.wantUpdate, params.Input.OfInputItemList[0].OfConfigurationUpdate != nil)
			after, err := json.Marshal(msg)
			require.NoError(t, err)
			assert.JSONEq(t, string(before), string(after))
		})
	}
}

func TestBuildParams_TextFormatNormalization(t *testing.T) {
	format := &OpenAIResponsesTextFormat{Type: OpenAIResponsesTextFormatJSONSchema, Name: "format", Schema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"string","pattern":"(?=x)"}},"required":["value"],"additionalProperties":false}`)}
	original := string(format.Schema)
	msg := provider.NewSystemMessage("")
	msg.ProviderOptions = provider.BuildProviderOptions(OpenAIPartOptions{TextFormatUpdate: format})
	body, warnings := buildBody(t, "gpt-6", provider.CallOptions{Prompt: []provider.Message{msg, provider.UserText("hi")}, ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{TextFormat: format})})
	requestFormat := body["text"].(map[string]any)["format"]
	updateFormat := body["input"].([]any)[0].(map[string]any)["text"].(map[string]any)["format"]
	assert.Equal(t, requestFormat, updateFormat)
	assert.NotEmpty(t, warnings)
	assert.NotContains(t, requestFormat.(map[string]any), "strict")
	assert.JSONEq(t, original, string(format.Schema))
}
