package azure

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/grafana/ai-sdk/providers/azure/foundry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAnthropic_InlineTools(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, restricted := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/restricted=%t", stream, restricted), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					assert.Contains(t, r.Header.Get("Anthropic-Beta"), "inline-tools-2026-09-15")
					var body struct {
						Messages []json.RawMessage `json:"messages"`
					}
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					if assert.Len(t, body.Messages, 2) {
						assert.JSONEq(t, `{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","input_schema":{"type":"object"}}}}]}`, string(body.Messages[1]))
					}
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, err := fmt.Fprint(w, foundrySyntheticStream)
						assert.NoError(t, err)
					} else {
						w.Header().Set("Content-Type", "application/json")
						_, err := fmt.Fprint(w, foundrySyntheticResponse)
						assert.NoError(t, err)
					}
				}))
				t.Cleanup(server.Close)
				model, err := NewAnthropic(foundry.Config{BaseURL: server.URL, APIKey: "test-key"}, "claude-sonnet-4-5", "sweden-sonnet", anthropic.WithRequestOptions(option.WithMaxRetries(0)))
				require.NoError(t, err)
				tool := provider.Tool{Type: provider.ToolTypeFunction, Name: "lookup", InputSchema: json.RawMessage(`{"type":"object"}`)}
				msg := provider.NewSystemMessage("")
				msg.ProviderOptions = provider.BuildProviderOptions(anthropic.AnthropicSystemMessageOptions{ToolChanges: []anthropic.ToolChange{{Type: anthropic.ToolAddition, Tool: &tool}}})
				opts := provider.CallOptions{MaxOutputTokens: new(2048), Prompt: []provider.Message{provider.UserText("hello"), msg}}
				if restricted {
					opts.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceNone}
					opts.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object","additionalProperties":true}`)}
				}
				if stream {
					var result *provider.StreamResult
					result, err = model.DoStream(t.Context(), opts)
					if err == nil {
						for part := range result.Stream {
							assert.NotEqual(t, provider.PartError, part.Type)
						}
					}
				} else {
					_, err = model.DoGenerate(t.Context(), opts)
				}
				if restricted {
					require.ErrorContains(t, err, "conflicts with tool choice")
					assert.Zero(t, calls.Load())
				} else {
					require.NoError(t, err)
					assert.Equal(t, int32(1), calls.Load())
				}
			})
		}
	}
}
