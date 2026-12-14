package openai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/output"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponses_TextFormatKeepsCurrentOutputValidation(t *testing.T) {
	initial := OpenAIResponsesTextFormat{Type: OpenAIResponsesTextFormatJSONSchema, Name: "initial", Schema: json.RawMessage(`{"type":"object","properties":{"old":{"type":"string"}},"required":["old"],"additionalProperties":false}`)}
	current := json.RawMessage(`{"type":"object","properties":{"current":{"type":"number"}},"required":["current"],"additionalProperties":false}`)
	for _, tc := range []struct {
		name, text string
		valid      bool
	}{{"current-schema", `{"current":42}`, true}, {"initial-schema-only", `{"old":"value"}`, false}} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tc.name, stream), func(t *testing.T) {
				var currentSchema schema.Schema
				require.NoError(t, json.Unmarshal(current, &currentSchema))
				out, err := output.Object[map[string]any](currentSchema)
				require.NoError(t, err)
				update := initial
				update.Name = "current"
				update.Schema = current
				message := provider.NewSystemMessage("")
				message.ProviderOptions = provider.BuildProviderOptions(OpenAIPartOptions{TextFormatUpdate: &update})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var request map[string]json.RawMessage
					if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
						return
					}
					var text struct {
						Format struct {
							Name   string
							Schema json.RawMessage
						}
					}
					if !assert.NoError(t, json.Unmarshal(request["text"], &text)) {
						return
					}
					assert.Equal(t, "initial", text.Format.Name)
					assert.JSONEq(t, string(initial.Schema), string(text.Format.Schema))
					quoted, _ := json.Marshal(tc.text)
					item := `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":` + string(quoted) + `,"annotations":[]}]}`
					response := `{"id":"resp_1","created_at":0,"model":"gpt-6","status":"completed","output":[` + item + `],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
					if string(request["stream"]) != "true" {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, response)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, transportSSE([]string{`{"type":"response.created","response":{"id":"resp_1","created_at":0,"model":"gpt-6"}}`, `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":` + string(quoted) + `}`, `{"type":"response.output_item.done","output_index":0,"item":` + item + `}`, `{"type":"response.completed","response":` + response + `}`}))
				}))
				defer server.Close()
				model := NewResponses("synthetic", "gpt-6", WithRequestOptions(option.WithBaseURL(server.URL), option.WithMaxRetries(0)))
				messages := aisdk.WithModelMessages(provider.UserText("before"), message, provider.UserText("after"))
				options := aisdk.WithProviderOptions(OpenAIResponsesOptions{TextFormat: &initial})
				if stream {
					result := output.StreamObject[map[string]any](t.Context(), model, out, messages, options)
					for range result.FullStream() {
					}
					_, err = result.Object()
				} else {
					result, generateErr := output.GenerateObject[map[string]any](t.Context(), model, out, messages, options)
					require.NoError(t, generateErr)
					_, err = result.Object()
				}
				if tc.valid {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, aisdk.ErrNoObjectGenerated)
				}
			})
		}
	}
}
