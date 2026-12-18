package mantle

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewResponses_TextFormatAndCacheComparison(t *testing.T) {
	format := &openai.OpenAIResponsesTextFormat{Type: openai.OpenAIResponsesTextFormatText}
	for _, tc := range []struct {
		name               string
		stream, positioned bool
	}{{"generate", false, false}, {"stream", true, false}, {"reject-positioned-generate", false, true}, {"reject-positioned-stream", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				var body map[string]json.RawMessage
				require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
				assert.JSONEq(t, `{"format":{"type":"text"}}`, string(body["text"]))
				assert.JSONEq(t, `{"comparison_response_id":"resp_previous"}`, string(body["prompt_cache_options"]))
				const response = `{"id":"resp_mantle","created_at":0,"model":"openai.gpt-6-sol","status":"completed","output":[],"prompt_cache_diagnostics":{"type":"cache_hit","comparison_reusable_tokens":10}}`
				if !tc.stream {
					return jsonHTTPResponse(req, http.StatusOK, response), nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(`data: {"type":"response.created","response":` + response + "}\n\n" + `data: {"type":"response.completed","response":` + response + "}\n\n")), Request: req}, nil
			})}
			model, err := NewResponses(t.Context(), "openai.gpt-6-sol", Config{BaseURL: "https://mantle.example.test/openai/v1", SkipAuth: true}, option.WithHTTPClient(client), option.WithMaxRetries(0))
			require.NoError(t, err)
			call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, ProviderOptions: provider.BuildProviderOptions(openai.OpenAIResponsesOptions{TextFormat: format, PromptCacheOptions: &openai.PromptCacheOptions{ComparisonResponseID: "resp_previous"}})}
			if tc.positioned {
				message := provider.NewSystemMessage("")
				message.ProviderOptions = provider.BuildProviderOptions(openai.OpenAIPartOptions{TextFormatUpdate: format})
				call.Prompt = append(call.Prompt, message)
			}
			var metadata provider.ProviderMetadata
			if tc.stream {
				result, streamErr := model.DoStream(t.Context(), call)
				err = streamErr
				if err == nil {
					for part := range result.Stream {
						if part.Type == provider.PartFinish {
							metadata = part.ProviderMetadata
						}
					}
				}
			} else {
				result, generateErr := model.DoGenerate(t.Context(), call)
				err = generateErr
				if err == nil {
					metadata = result.ProviderMetadata
				}
			}
			if tc.positioned {
				require.ErrorIs(t, err, provider.ErrUnsupportedFunctionality)
				assert.Zero(t, calls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, calls)
			assert.JSONEq(t, `{"responseId":"resp_mantle","promptCacheDiagnostics":{"type":"cache_hit","comparison_reusable_tokens":10}}`, string(metadata["openai"]))
		})
	}
}
