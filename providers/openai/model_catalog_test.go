package openai

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type catalogEvidence struct {
	UpstreamCommit    string
	Package           string
	ResponsesModelIDs []string
	Models            []struct {
		ID                             string
		IsReasoningModel               bool
		SystemMessageMode              string
		SupportsFlexProcessing         bool
		SupportsPriorityProcessing     bool
		SupportsNonReasoningParameters bool
		LogprobsRequireNonReasoning    bool
		SupportsConfigurationUpdate    bool
		SupportsAsyncToolCalling       bool
		SupportsPromptCacheRetention   bool
		SupportedReasoningEfforts      []string
	}
}

func TestModelCatalog_PinnedUpstream(t *testing.T) {
	data, err := os.ReadFile("testdata/model-catalog/capabilities.json")
	require.NoError(t, err)
	var evidence catalogEvidence
	require.NoError(t, json.Unmarshal(data, &evidence))
	require.Equal(t, "71aa4dd03a840c9a98bc7426402a96fb9fe147c2", evidence.UpstreamCommit)
	require.Equal(t, "@ai-sdk/openai@4.0.125", evidence.Package)
	require.Len(t, evidence.Models, 175)
	assert.Equal(t, evidence.ResponsesModelIDs, ModelIDs())
	for _, tc := range evidence.Models {
		t.Run(tc.ID, func(t *testing.T) {
			caps := getModelCapabilities(tc.ID)
			assert.Equal(t, tc.IsReasoningModel, caps.isReasoningModel, "reasoning")
			assert.Equal(t, tc.SystemMessageMode, caps.systemMessageMode, "system role")
			assert.Equal(t, tc.SupportsFlexProcessing, caps.supportsFlexProcessing, "flex")
			assert.Equal(t, tc.SupportsPriorityProcessing, caps.supportsPriorityProcessing, "priority")
			assert.Equal(t, tc.SupportsNonReasoningParameters, caps.supportsNonReasoningParameters, "sampling")
			assert.Equal(t, tc.LogprobsRequireNonReasoning, caps.logprobsRequireNonReasoning, "logprobs")
			assert.Equal(t, tc.SupportsConfigurationUpdate, caps.supportsConfigurationUpdate, "configuration")
			assert.Equal(t, tc.SupportsAsyncToolCalling, caps.supportsAsyncToolCalling, "async")
			assert.Equal(t, tc.SupportsPromptCacheRetention, caps.supportsPromptCacheRetention, "retention")
			assert.Equal(t, tc.SupportedReasoningEfforts, caps.supportedReasoningEfforts, "efforts")
		})
	}
}

func TestModelCatalog_RequestRegressions(t *testing.T) {
	for _, modelID := range []string{"o3-mini", "o4-mini"} {
		t.Run(modelID, func(t *testing.T) {
			body, warnings := buildBody(t, modelID, provider.CallOptions{Reasoning: provider.ReasoningNone})
			assert.Equal(t, map[string]any{"effort": "low", "summary": "detailed"}, body["reasoning"])
			assert.Equal(t, []provider.Warning{{Type: provider.WarnCompatibility, Feature: "reasoning", Details: `reasoning "none" is not directly supported by this model. mapped to effort "low".`}}, warnings)
		})
	}
	for _, modelID := range []string{"gpt-5.1-chat-latest", "gpt-5.2-chat-latest", "gpt-5.3-chat-latest", "gpt-5.2-codex", "gpt-5.2-pro", "gpt-5.4-pro"} {
		t.Run(modelID+" sampling", func(t *testing.T) {
			temp, topP := 0.5, 0.9
			body, warnings := buildBody(t, modelID, provider.CallOptions{Temperature: &temp, TopP: &topP, ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{ReasoningEffort: "none"})})
			assert.NotContains(t, body, "temperature")
			assert.NotContains(t, body, "top_p")
			assert.Equal(t, []provider.Warning{
				{Type: provider.WarnUnsupported, Feature: "temperature", Details: "temperature is not supported for reasoning models"},
				{Type: provider.WarnUnsupported, Feature: "topP", Details: "topP is not supported for reasoning models"},
			}, warnings)
		})
	}
	for _, modelID := range []string{"gpt-5-nano", "gpt-5.4-nano"} {
		t.Run(modelID+" priority", func(t *testing.T) {
			body, warnings := buildBody(t, modelID, provider.CallOptions{ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{ServiceTier: "priority"})})
			assert.Equal(t, "priority", body["service_tier"])
			assert.Empty(t, warnings)
		})
	}
	for _, tc := range []struct {
		model     string
		retention bool
	}{
		{"gpt-5.6", true}, {"gpt-5.6-luna", true}, {"gpt-5.6-sol", true}, {"gpt-5.6-terra", true},
		{"gpt-6-sol", false}, {"gpt-5.99", false}, {"gpt-99", false}, {"o99", false},
	} {
		t.Run(tc.model+" independent retention and update", func(t *testing.T) {
			body, warnings := buildBody(t, tc.model, provider.CallOptions{
				Prompt:          []provider.Message{provider.UserText("hi")},
				ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{ReasoningEffortUpdate: OpenAIReasoningEffortUpdateHigh, PromptCacheRetention: "24h"}),
			})
			input, ok := body["input"].([]any)
			require.True(t, ok)
			require.Len(t, input, 2)
			assert.Equal(t, map[string]any{"type": "configuration_update", "reasoning": map[string]any{"effort": "high"}}, input[0])
			if tc.retention {
				assert.Equal(t, "24h", body["prompt_cache_retention"])
				assert.Empty(t, warnings)
			} else {
				assert.NotContains(t, body, "prompt_cache_retention")
				assert.Equal(t, []provider.Warning{{Type: provider.WarnUnsupported, Feature: "promptCacheRetention", Details: "promptCacheRetention is not supported by GPT-6 and later models; use promptCacheOptions instead"}}, warnings)
			}
		})
	}
	for _, modelID := range []string{"gpt-5.99", "o99"} {
		t.Run(modelID+" logprobs", func(t *testing.T) {
			count := int64(5)
			body, warnings := buildBody(t, modelID, provider.CallOptions{ProviderOptions: withOpenAIOptions(OpenAIResponsesOptions{ReasoningEffort: "none", Logprobs: &LogprobsOption{Int: &count}, Include: []string{"message.output_text.logprobs"}})})
			assert.NotContains(t, body, "top_logprobs")
			assert.NotContains(t, body, "include")
			assert.Equal(t, []provider.Warning{{Type: provider.WarnUnsupported, Feature: "logprobs", Details: "logprobs is not supported for reasoning models"}}, warnings)
		})
	}
}
