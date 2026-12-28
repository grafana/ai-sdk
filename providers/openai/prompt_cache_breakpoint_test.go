package openai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildParams_PromptCacheBreakpointNamespaces(t *testing.T) {
	explicit := OpenAIPartOptions{PromptCacheBreakpoint: &PromptCacheBreakpoint{Mode: "explicit"}}

	tests := []struct {
		name         string
		providerName string
		options      provider.ProviderOptions
		sent         bool
	}{
		{"azure reads openai", "azure", provider.ProviderOptions{"openai": explicit}, true},
		{"azure reads openai beside other azure options", "azure", provider.ProviderOptions{
			"azure":  OpenAIPartOptions{ImageDetail: "high"},
			"openai": explicit,
		}, true},
		{"azure reads azure", "azure", provider.ProviderOptions{"azure": explicit}, true},
		{"openai ignores azure", "openai", provider.ProviderOptions{"azure": explicit}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params, _, _, err := buildParamsForProvider("gpt-5.6-sol", provider.CallOptions{
				Prompt: []provider.Message{{
					Role:    provider.RoleUser,
					Content: []provider.ContentPart{{Type: provider.ContentPartTypeText, Text: "hi", ProviderOptions: tt.options}},
				}},
			}, tt.providerName)
			require.NoError(t, err)

			body, err := json.Marshal(params)
			require.NoError(t, err)
			assert.Equal(t, tt.sent, strings.Contains(string(body), `"prompt_cache_breakpoint"`), string(body))
		})
	}
}

func TestOpenAIPartOptionsFor_AzureBreakpointWins(t *testing.T) {
	po := openAIPartOptionsFor(provider.ProviderOptions{
		"azure":  OpenAIPartOptions{PromptCacheBreakpoint: &PromptCacheBreakpoint{Mode: "azure-mode"}},
		"openai": OpenAIPartOptions{PromptCacheBreakpoint: &PromptCacheBreakpoint{Mode: "openai-mode"}},
	}, "azure")

	require.NotNil(t, po.PromptCacheBreakpoint)
	assert.Equal(t, "azure-mode", po.PromptCacheBreakpoint.Mode)
}

func TestModel_PromptCacheBreakpointByIdentity(t *testing.T) {
	explicit := OpenAIPartOptions{PromptCacheBreakpoint: &PromptCacheBreakpoint{Mode: "explicit"}}

	tests := []struct {
		name      string
		modelOpts []Option
		namespace string
		sent      bool
	}{
		{"azure identity reads openai", []Option{WithProviderName("azure.responses")}, "openai", true},
		{"default identity ignores azure", nil, "azure", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body []byte
			model := additionalToolsModel(func(req *http.Request) (*http.Response, error) {
				var err error
				body, err = io.ReadAll(req.Body)
				require.NoError(t, err)
				return nil, errors.New("stop after capturing the request")
			}, tt.modelOpts...)

			_, err := model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{{
				Role: provider.RoleUser,
				Content: []provider.ContentPart{{
					Type:            provider.ContentPartTypeText,
					Text:            "hi",
					ProviderOptions: provider.ProviderOptions{tt.namespace: explicit},
				}},
			}}})

			require.Error(t, err)
			require.NotEmpty(t, body)
			assert.Equal(t, tt.sent, strings.Contains(string(body), `"prompt_cache_breakpoint"`), string(body))
		})
	}
}
