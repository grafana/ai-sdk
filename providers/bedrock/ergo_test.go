package bedrock

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErgo_HTTPRequests(t *testing.T) {
	models := []string{"us.amazon.ergo-1.0", "global.amazon.ergo-1.0", "arn:aws:bedrock:us-east-1:123456789012:inference-profile/global.amazon.ergo-1.0"}
	cases := []struct {
		name      string
		reasoning provider.ReasoningEffort
		explicit  *ReasoningConfig
		raw       map[string]any
		want      string
		warning   string
	}{
		{name: "unset"},
		{name: "provider default", reasoning: provider.ReasoningProviderDefault},
		{name: "none", reasoning: provider.ReasoningNone, want: `{"reasoning":{"effort":"low"}}`, warning: "none"},
		{name: "minimal", reasoning: provider.ReasoningMinimal, want: `{"reasoning":{"effort":"low"}}`, warning: "minimal"},
		{name: "low", reasoning: provider.ReasoningLow, want: `{"reasoning":{"effort":"low"}}`},
		{name: "medium", reasoning: provider.ReasoningMedium, want: `{"reasoning":{"effort":"medium"}}`},
		{name: "high", reasoning: provider.ReasoningHigh, want: `{"reasoning":{"effort":"high"}}`},
		{name: "xhigh", reasoning: provider.ReasoningXHigh, want: `{"reasoning":{"effort":"xhigh"}}`},
		{name: "max", reasoning: provider.ReasoningMax, want: `{"reasoning":{"effort":"max"}}`},
		{name: "summary", reasoning: provider.ReasoningHigh, raw: map[string]any{"reasoning": map[string]any{"summary": "auto"}}, want: `{"reasoning":{"effort":"high","summary":"auto"}}`},
		{name: "explicit effort", explicit: &ReasoningConfig{MaxReasoningEffort: "xhigh"}, want: `{"reasoning":{"effort":"xhigh"}}`},
		{name: "explicit beats portable", reasoning: provider.ReasoningNone, explicit: &ReasoningConfig{MaxReasoningEffort: "max"}, want: `{"reasoning":{"effort":"max"}}`},
		{name: "derived beats raw effort", reasoning: provider.ReasoningHigh, raw: map[string]any{"reasoning": map[string]any{"effort": "low", "summary": "auto"}}, want: `{"reasoning":{"effort":"high","summary":"auto"}}`},
		{name: "disabled", reasoning: provider.ReasoningHigh, explicit: &ReasoningConfig{Type: "disabled", MaxReasoningEffort: "max", BudgetTokens: 1024}},
	}
	for _, modelID := range models {
		for _, stream := range []bool{false, true} {
			for _, tc := range cases {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", modelID, stream, tc.name), func(t *testing.T) {
					requests := make(chan []byte, 1)
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						body, err := io.ReadAll(r.Body)
						if err != nil {
							http.Error(w, err.Error(), 400)
							return
						}
						requests <- body
						if stream {
							w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
							_, _ = w.Write(encodeFixtures(t, `{"messageStart":{"role":"assistant"}}`, `{"messageStop":{"stopReason":"end_turn"}}`, `{"metadata":{"usage":{"inputTokens":1,"outputTokens":1}}}`))
						} else {
							w.Header().Set("Content-Type", "application/json")
							_, _ = w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1}}`))
						}
					}))
					defer server.Close()
					temperature, topP, topK, maxTokens := 0.5, 0.7, 20, 512
					opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, Reasoning: tc.reasoning, Temperature: &temperature, TopP: &topP, TopK: &topK, MaxOutputTokens: &maxTokens, StopSequences: []string{"END"}, ProviderOptions: provider.BuildProviderOptions(BedrockOptions{ReasoningConfig: tc.explicit, AdditionalModelRequestFields: tc.raw})}
					before, err := json.Marshal(opts.ProviderOptions)
					require.NoError(t, err)
					model := New(modelID, WithBaseURL(server.URL), WithCredentials(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")))
					var warnings []provider.Warning
					if stream {
						result, err := model.DoStream(context.Background(), opts)
						require.NoError(t, err)
						for part := range result.Stream {
							if part.Type == provider.PartStreamStart {
								warnings = part.Warnings
							}
							require.NotEqual(t, provider.PartError, part.Type)
						}
					} else {
						result, err := model.DoGenerate(context.Background(), opts)
						require.NoError(t, err)
						warnings = result.Warnings
					}
					require.Len(t, requests, 1)
					var body map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(<-requests, &body))
					assert.JSONEq(t, `{"maxTokens":512,"topK":20}`, string(body["inferenceConfig"]))
					if tc.want == "" {
						assert.NotContains(t, body, "additionalModelRequestFields")
					} else {
						assert.JSONEq(t, tc.want, string(body["additionalModelRequestFields"]))
					}
					var wantWarnings []provider.Warning
					if tc.warning != "" {
						wantWarnings = append(wantWarnings, provider.Warning{Type: provider.WarnCompatibility, Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", tc.warning, "low")})
					}
					for _, feature := range []string{"temperature", "topP", "stopSequences"} {
						wantWarnings = append(wantWarnings, provider.Warning{Type: provider.WarnUnsupported, Feature: feature, Details: feature + " is not supported by this model on the Converse API"})
					}
					assert.Equal(t, wantWarnings, warnings)
					after, err := json.Marshal(opts.ProviderOptions)
					require.NoError(t, err)
					assert.JSONEq(t, string(before), string(after))
				})
			}
		}
	}
}

func TestErgo_OtherModelSettings(t *testing.T) {
	for _, tc := range []struct {
		model    string
		want     string
		rejected []string
	}{
		{"us.amazon.nova-pro-v1:0", `{"temperature":0.5,"topP":0.7,"stopSequences":["END"]}`, nil},
		{"openai.gpt-oss-120b-1:0", `{"temperature":0.5,"topP":0.7}`, []string{"stopSequences"}},
		{"us.openai.gpt-5.2", ``, []string{"temperature", "topP", "stopSequences"}},
	} {
		t.Run(tc.model, func(t *testing.T) {
			temperature, topP := 0.5, 0.7
			req, warnings, _ := mustBuildRequest(t, tc.model, provider.CallOptions{Temperature: &temperature, TopP: &topP, StopSequences: []string{"END"}})
			body := marshalRequestBody(t, req)
			if tc.want == "" {
				assert.NotContains(t, body, "inferenceConfig")
			} else {
				assert.JSONEq(t, tc.want, string(body["inferenceConfig"]))
			}
			require.Len(t, warnings, len(tc.rejected))
			for i, feature := range tc.rejected {
				assert.Equal(t, provider.Warning{Type: provider.WarnUnsupported, Feature: feature, Details: feature + " is not supported by this model on the Converse API"}, warnings[i])
			}
		})
	}
}

func TestErgo_TemperatureIsRejectedWithoutClamping(t *testing.T) {
	for _, temperature := range []float64{-0.5, 1.7} {
		t.Run(fmt.Sprint(temperature), func(t *testing.T) {
			req, warnings, _ := mustBuildRequest(t, "us.amazon.ergo-1.0", provider.CallOptions{Temperature: &temperature})
			assert.Nil(t, req.InferenceConfig)
			assert.Equal(t, []provider.Warning{{Type: provider.WarnUnsupported, Feature: "temperature", Details: "temperature is not supported by this model on the Converse API"}}, warnings)
		})
	}
}
