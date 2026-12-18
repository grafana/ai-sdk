package messages

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_UnsupportedToolStream(t *testing.T) {
	for _, tc := range []struct {
		fixture  string
		declared string
	}{
		{fixture: "anthropic/recorded/web-search-citations", declared: "web_search"},
		{fixture: "openai/recorded/computer-call"},
		{fixture: "openai/upstream/custom-tool-continuation", declared: "write_sql"},
		{fixture: "openai/upstream/apply-patch-continuation"},
		{fixture: "openai/upstream/apply-patch-delete"},
		{fixture: "openai/upstream/shell"},
		{fixture: "openai/upstream/local-shell-continuation"},
		{fixture: "openai/upstream/programmatic-tool-calling", declared: "program"},
		{fixture: "openai/upstream/client-tool-search-1"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			parts := loadFirstProviderStream(t, tc.fixture)
			h := testHandler(t, &fakeModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return streamOf(parts...), nil
			}})
			settings := ""
			if tc.declared != "" {
				settings = fmt.Sprintf(`,"tools":[{"name":%q}]`, tc.declared)
			}
			w := serveToolOutput(t, h, true, settings)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"upstream failure\"}}\n\n")
			assert.NotContains(t, w.Body.String(), `"type":"tool_use"`)
			assert.NotContains(t, w.Body.String(), "event: message_delta\n")
			assert.NotContains(t, w.Body.String(), "event: message_stop\n")
		})
	}
}

func TestHandler_UnsupportedUnaryTool(t *testing.T) {
	for _, tc := range []struct {
		name          string
		toolName      string
		providerOwned bool
	}{
		{name: "undeclared", toolName: "other"},
		{name: "provider owned", toolName: "lookup", providerOwned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := testHandler(t, &fakeModel{generate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
				return &provider.GenerateResult{
					Content:      []provider.GenerateContentPart{{Type: provider.ContentToolCall, ToolCallID: "call", ToolName: tc.toolName, Input: []byte(`{}`), ProviderExecuted: tc.providerOwned}},
					FinishReason: provider.FinishReason{Unified: provider.FinishReasonToolCalls},
				}, nil
			}})
			w := serveToolOutput(t, h, false, `,"tools":[{"name":"lookup"}]`)
			assert.Equal(t, http.StatusBadGateway, w.Code)
			assert.JSONEq(t, `{"type":"error","error":{"type":"api_error","message":"upstream failure"}}`, w.Body.String())
		})
	}
}

func serveToolOutput(t *testing.T, h http.Handler, streaming bool, settings string) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"model":"alias","max_tokens":8,"messages":[{"role":"user","content":"hi"}],"stream":%t%s}`, streaming, settings)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}
