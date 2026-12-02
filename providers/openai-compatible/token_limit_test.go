package openaicompatible

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenLimit_FieldSelection(t *testing.T) {
	m := &model{modelID: "native", providerName: "vendor"}
	limit := 7
	for _, tc := range []struct {
		name    string
		options provider.ProviderOptions
		want    string
	}{
		{"default", nil, "max_tokens"},
		{"typed", provider.BuildProviderOptions(OpenAIOptions{MaxTokensField: MaxTokensFieldCompletion}), "max_completion_tokens"},
		{"raw alias", provider.ProviderOptions{"vendor": provider.RawProviderOption{
			Key: "vendor", Raw: json.RawMessage(`{"MaxTokensField":"max_completion_tokens"}`),
		}}, "max_completion_tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := provider.CallOptions{ProviderOptions: tc.options}
			body, _, err := m.buildRequest(options, false)
			require.NoError(t, err)
			assert.NotContains(t, body, "max_tokens")
			assert.NotContains(t, body, "max_completion_tokens")
			options.MaxOutputTokens = &limit
			body, _, err = m.buildRequest(options, false)
			require.NoError(t, err)
			assert.Equal(t, limit, body[tc.want])
			assert.NotContains(t, body, "MaxTokensField")
			assert.NotContains(t, body, "maxTokensField")
		})
	}
}

func TestTokenLimit_InvalidSelectorWithoutBudget(t *testing.T) {
	options := provider.BuildProviderOptions(OpenAIOptions{MaxTokensField: "messages"})
	_, _, err := (&model{providerName: "vendor"}).buildRequest(provider.CallOptions{ProviderOptions: options}, false)
	require.Error(t, err)
}
