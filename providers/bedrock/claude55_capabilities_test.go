package bedrock

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildRequest_AdaptiveOnlyClaudeTools(t *testing.T) {
	for _, tc := range []struct {
		modelID    string
		wantNative bool
	}{
		{"us.anthropic.claude-opus-5-5-v1:0", true},
		{"global.anthropic.claude-opus-5-6", true},
		{"us.anthropic.claude-sonnet-5-6", true},
		{"global.anthropic.claude-fable-5-1", false},
		{"us.anthropic.claude-fable-5-2", false},
	} {
		t.Run(tc.modelID, func(t *testing.T) {
			temp, topP, topK := 0.5, 0.9, 10
			opts := provider.CallOptions{
				Prompt:      []provider.Message{provider.UserText("Hello")},
				Temperature: &temp, TopP: &topP, TopK: &topK,
				Tools: []provider.Tool{
					{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(claude5ClosedSchema)},
					{Type: provider.ToolTypeFunction, Name: "search", InputSchema: json.RawMessage(claude5ClosedSchema)},
				},
				ToolChoice: &provider.ToolChoice{Type: provider.ToolChoiceRequired},
			}
			req, warnings, _ := mustBuildRequest(t, tc.modelID, opts)
			if req.InferenceConfig != nil {
				assert.Nil(t, req.InferenceConfig.Temperature)
				assert.Nil(t, req.InferenceConfig.TopP)
				assert.Nil(t, req.InferenceConfig.TopK)
			}
			require.NotNil(t, req.ToolConfig)
			assert.Equal(t, &toolChoiceUnion{Auto: &struct{}{}}, req.ToolConfig.ToolChoice)
			assert.Len(t, req.ToolConfig.Tools, 2)
			features := make([]string, len(warnings))
			for i, warning := range warnings {
				features[i] = warning.Feature
			}
			assert.ElementsMatch(t, []string{"temperature", "topP", "topK", "toolChoice"}, features)

			opts.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "search"}
			opts.Temperature, opts.TopP, opts.TopK = nil, nil, nil
			req, warnings, _ = mustBuildRequest(t, tc.modelID, opts)
			require.NotNil(t, req.ToolConfig)
			assert.Equal(t, &toolChoiceUnion{Auto: &struct{}{}}, req.ToolConfig.ToolChoice)
			require.Len(t, req.ToolConfig.Tools, 1)
			assert.Equal(t, "search", req.ToolConfig.Tools[0].ToolSpec.Name)
			require.Len(t, warnings, 1)
			assert.Equal(t, "toolChoice", warnings[0].Feature)

			opts.Tools, opts.ToolChoice = nil, nil
			opts.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(claude5ClosedSchema)}
			req, _, meta := mustBuildRequest(t, tc.modelID, opts)
			assert.False(t, meta.usesJSONResponseTool)
			assert.Equal(t, !tc.wantNative, meta.usesJSONInstruction)
			assert.Nil(t, req.ToolConfig)
			if tc.wantNative {
				assert.Contains(t, req.AdditionalModelRequestFields, "output_config")
			} else {
				require.NotEmpty(t, req.System)
				assert.Contains(t, req.System[0].Text, claude5ClosedSchema)
			}

			opts.ProviderOptions = provider.BuildProviderOptions(BedrockOptions{StructuredOutputMode: StructuredOutputModeJSONTool})
			req, _, meta = mustBuildRequest(t, tc.modelID, opts)
			assert.True(t, meta.usesJSONInstruction)
			assert.False(t, meta.usesJSONResponseTool)
			assert.Nil(t, req.ToolConfig)

			req, warnings, _ = mustBuildRequest(t, tc.modelID, provider.CallOptions{
				Prompt:    []provider.Message{provider.UserText("Hello")},
				Reasoning: provider.ReasoningNone,
			})
			raw, err := json.Marshal(req.AdditionalModelRequestFields)
			require.NoError(t, err)
			assert.JSONEq(t, `{"thinking":{"type":"adaptive"},"output_config":{"effort":"low"}}`, string(raw))
			require.Len(t, warnings, 1)
			assert.Equal(t, "reasoning", warnings[0].Feature)
		})
	}
}
