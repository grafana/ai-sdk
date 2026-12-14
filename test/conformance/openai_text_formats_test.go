package conformance

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAITextFormats_PinnedProvider(t *testing.T) {
	var cases []struct {
		Name    string
		Model   string
		Options provider.CallOptions
	}
	var expected []struct {
		Name     string
		Rejected bool
		Request  json.RawMessage
		Metadata json.RawMessage
	}
	data, err := os.ReadFile("testdata/openai-text-formats/cases.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &cases))
	data, err = os.ReadFile("testdata/openai-text-formats/expected.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &expected))
	require.Len(t, expected, len(cases))
	for i, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			require.Equal(t, tc.Name, expected[i].Name)
			requests := make(chan map[string]json.RawMessage, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
					return
				}
				projected := map[string]json.RawMessage{}
				for _, key := range []string{"input", "text", "prompt_cache_options", "temperature", "top_p"} {
					if value, ok := body[key]; ok {
						projected[key] = value
					}
				}
				requests <- projected
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"resp_current","created_at":0,"status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1},"prompt_cache_diagnostics":{"type":"cache_miss","reason":null,"cache_missed_tokens":0,"comparison_reusable_tokens":12,"ignored":true}}`)
			}))
			defer server.Close()
			model := openai.NewResponses("synthetic", tc.Model, openai.WithRequestOptions(option.WithBaseURL(server.URL), option.WithMaxRetries(0)))
			result, err := model.DoGenerate(t.Context(), tc.Options)
			if expected[i].Rejected {
				require.Error(t, err)
				assert.Empty(t, requests)
				return
			}
			require.NoError(t, err)
			require.Len(t, requests, 1)
			actual, err := json.Marshal(<-requests)
			require.NoError(t, err)
			assert.JSONEq(t, string(expected[i].Request), string(actual))
			actual, err = json.Marshal(result.ProviderMetadata)
			require.NoError(t, err)
			assert.JSONEq(t, string(expected[i].Metadata), string(actual))
		})
	}
}
