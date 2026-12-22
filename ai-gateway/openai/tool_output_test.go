package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	"github.com/grafana/ai-sdk/ai-gateway/openai/responses"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdapters_StreamDeclaredFunctionsOnly(t *testing.T) {
	for _, tc := range []struct {
		fixture  string
		declared bool
	}{
		{fixture: "recorded/computer-call"},
		{fixture: "upstream/apply-patch-continuation"},
		{fixture: "upstream/apply-patch-delete"},
		{fixture: "upstream/client-tool-search-1"},
		{fixture: "recorded/tool-call", declared: true},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			f, err := os.Open(filepath.Join("..", "..", "test", "conformance", "openai", tc.fixture, "expected-provider-parts.jsonl"))
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, f.Close()) })
			var golden struct {
				Parts []provider.StreamPart `json:"parts"`
			}
			require.NoError(t, json.NewDecoder(f).Decode(&golden))
			require.NotEmpty(t, golden.Parts)

			c, err := catalog.NewStatic([]catalog.StaticEntry{{
				Info:  catalog.ModelInfo{ID: "model"},
				Model: &streamModel{parts: golden.Parts},
			}})
			require.NoError(t, err)
			runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
			require.NoError(t, err)
			chatHandler, err := chatcompletions.New(runtime)
			require.NoError(t, err)
			responsesHandler, err := responses.New(runtime)
			require.NoError(t, err)

			for _, adapter := range []struct {
				path     string
				handler  http.Handler
				request  string
				function string
				success  string
			}{
				{chatcompletions.Path, chatHandler, `{"model":"model","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"get_weather"}}]}`, `"tool_calls":[`, "data: [DONE]"},
				{responses.Path, responsesHandler, `{"model":"model","stream":true,"store":false,"input":"hi","tools":[{"type":"function","name":"get_weather"}]}`, `"type":"function_call"`, "event: response.completed"},
			} {
				t.Run(strings.TrimPrefix(adapter.path, "/v1/"), func(t *testing.T) {
					req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, adapter.path, strings.NewReader(adapter.request))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					adapter.handler.ServeHTTP(w, req)
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					if tc.declared {
						assert.Contains(t, w.Body.String(), adapter.function)
						assert.Contains(t, w.Body.String(), adapter.success)
						assert.NotContains(t, w.Body.String(), `"code":"upstream_error"`)
					} else {
						body := w.Body.String()
						frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
						last := frames[len(frames)-1]
						assert.NotContains(t, body, adapter.function)
						assert.NotContains(t, body, adapter.success)
						assert.Contains(t, last, `"code":"upstream_error"`)
						if adapter.path == responses.Path {
							assert.True(t, strings.HasPrefix(last, "event: response.failed\n"))
							assert.NotContains(t, body, "event: response.function_call_arguments.")
						}
					}
				})
			}
		})
	}
}

type streamModel struct {
	parts []provider.StreamPart
}

func (*streamModel) SpecificationVersion() string               { return "v4" }
func (*streamModel) Provider() string                           { return "openai" }
func (*streamModel) ModelID() string                            { return "model" }
func (*streamModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (*streamModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, nil
}
func (m *streamModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	stream := make(chan provider.StreamPart, len(m.parts))
	for _, part := range m.parts {
		if part.Type != provider.PartRaw {
			stream <- part
		}
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}
