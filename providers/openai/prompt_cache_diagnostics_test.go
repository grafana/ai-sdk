package openai

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponses_PromptCacheDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, wire, want string }{
		{"present", `{"type":"cache_miss","reason":"prefix_mismatch","cache_missed_tokens":0,"comparison_reusable_tokens":42,"unknown":true}`, `{"type":"cache_miss","reason":"prefix_mismatch","cache_missed_tokens":0,"comparison_reusable_tokens":42}`},
		{"null-fields", `{"type":"future","reason":null,"cache_missed_tokens":null,"comparison_reusable_tokens":null}`, `{"type":"future","reason":null,"cache_missed_tokens":null,"comparison_reusable_tokens":null}`},
		{"only-type", `{"type":"comparison_response_not_found"}`, `{"type":"comparison_response_not_found"}`},
		{"absent", "", ""}, {"null", "null", ""}, {"missing-type", `{"reason":"bad"}`, ""}, {"invalid-type", `{"type":null}`, ""}, {"invalid-count", `{"type":"cache_hit","cache_missed_tokens":"1"}`, ""},
	} {
		for _, mode := range []string{"generate", "completed", "incomplete", "failed"} {
			for _, identity := range []string{"openai", "azure.responses"} {
				t.Run(tc.name+"/"+mode+"/"+identity, func(t *testing.T) {
					response := `{"id":"resp_1","created_at":0,"model":"gpt-4.1-mini","output":[],"status":"completed","usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1}`
					if tc.wire != "" {
						response += `,"prompt_cache_diagnostics":` + tc.wire
					}
					response += `}`
					model := inputTransformationsTestModel(t, identity, mode, response)
					var meta provider.ProviderMetadata
					if mode == "generate" {
						result, err := model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
						require.NoError(t, err)
						meta = result.ProviderMetadata
					} else {
						result, err := model.DoStream(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
						require.NoError(t, err)
						for part := range result.Stream {
							if part.Type == provider.PartFinish {
								meta = part.ProviderMetadata
							}
						}
					}
					namespace := "openai"
					if identity == "azure.responses" {
						namespace = "azure"
					}
					require.Len(t, meta, 1)
					var fields map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(meta[namespace], &fields))
					if tc.want == "" {
						assert.NotContains(t, fields, "promptCacheDiagnostics")
					} else {
						assert.JSONEq(t, tc.want, string(fields["promptCacheDiagnostics"]))
					}
				})
			}
		}
	}
}
