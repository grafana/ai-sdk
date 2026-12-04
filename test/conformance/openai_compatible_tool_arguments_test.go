//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	"github.com/grafana/ai-sdk/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAICompatibleToolArguments(t *testing.T) {
	dir := "testdata/openai-compatible-tool-arguments"
	data, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	require.NoError(t, err)
	var cases []struct {
		Name     string
		Response json.RawMessage
		Chunks   []json.RawMessage
	}
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	expected, err := readJSONL[struct {
		Name   string
		Unary  json.RawMessage
		Stream json.RawMessage
		Core   json.RawMessage
	}](filepath.Join(dir, "expected.jsonl"))
	require.NoError(t, err)
	require.Len(t, expected, len(cases))

	prompt := []provider.Message{provider.UserText("test")}
	callOpts := provider.CallOptions{Prompt: prompt}
	inputSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object"}`))
	require.NoError(t, err)
	for i, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			want := expected[i]
			require.Equal(t, tc.Name, want.Name)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Stream bool }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					http.Error(w, "invalid replay request", http.StatusBadRequest)
					return
				}
				if !request.Stream {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(tc.Response)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, chunk := range tc.Chunks {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
				}
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			}))
			t.Cleanup(server.Close)
			model := openaicompatible.New("test-model", openaicompatible.WithBaseURL(server.URL+"/v1"))

			t.Run("unary", func(t *testing.T) {
				result, err := model.DoGenerate(t.Context(), callOpts)
				require.NoError(t, err)
				got, err := json.Marshal(result.Content)
				require.NoError(t, err)
				assert.JSONEq(t, string(want.Unary), string(got))
			})

			t.Run("stream", func(t *testing.T) {
				result, err := model.DoStream(t.Context(), callOpts)
				require.NoError(t, err)
				var parts []provider.StreamPart
				for part := range result.Stream {
					switch part.Type {
					case provider.PartError:
						t.Errorf("unexpected provider error: %v", part.APICallError)
					case provider.PartToolInputStart, provider.PartToolInputDelta, provider.PartToolInputEnd, provider.PartToolCall:
						parts = append(parts, part)
					}
				}
				got, err := json.Marshal(parts)
				require.NoError(t, err)
				assert.JSONEq(t, string(want.Stream), string(got))
			})

			t.Run("core", func(t *testing.T) {
				executed := []json.RawMessage{}
				result := aisdk.StreamText(t.Context(), model,
					aisdk.WithModelMessages(prompt...),
					aisdk.WithMaxRetries(0),
					aisdk.WithStopWhen(aisdk.StepCountIs(1)),
					aisdk.WithTools(aisdk.ToolSet{"lookup": {
						InputSchema: inputSchema,
						Execute: func(_ context.Context, input json.RawMessage, _ aisdk.ToolExecutionOptions) (json.RawMessage, error) {
							executed = append(executed, input)
							return json.RawMessage(`"ok"`), nil
						},
					}}),
				)
				for range result.FullStream() {
				}
				require.NoError(t, result.Err())
				calls := result.ToolCalls()
				require.Len(t, calls, 1)
				got, err := json.Marshal(struct {
					Input    json.RawMessage   `json:"input"`
					Invalid  bool              `json:"invalid"`
					Executed []json.RawMessage `json:"executed"`
				}{calls[0].Input, calls[0].Invalid, executed})
				require.NoError(t, err)
				assert.JSONEq(t, string(want.Core), string(got))
			})
		})
	}
}
