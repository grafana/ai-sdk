package messages

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	anthropicoption "github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_RecordedMessagesNativeProfile(t *testing.T) {
	response, err := os.ReadFile("../../../test/conformance/anthropic/upstream/unary-text-generation/input.response.json")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, model, beta string
		tools             bool
	}{
		{name: "haiku text", model: "claude-haiku-4-5-20251001"},
		{name: "sonnet text", model: "claude-sonnet-4-6"},
		{name: "haiku function tool", model: "claude-haiku-4-5-20251001", tools: true, beta: "structured-outputs-2025-11-13"},
		{name: "sonnet function tool", model: "claude-sonnet-4-6", tools: true, beta: "structured-outputs-2025-11-13"},
		{name: "model without strict tools", model: "claude-3-haiku-20240307", tools: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type wire struct {
				beta, version string
				body          map[string]json.RawMessage
			}
			calls := make(chan wire, 1)
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				calls <- wire{beta: r.Header.Get("Anthropic-Beta"), version: r.Header.Get("Anthropic-Version"), body: body}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(response)
			}))
			t.Cleanup(backend.Close)
			model := anthropic.New("test", tc.model, anthropic.WithRequestOptions(anthropicoption.WithBaseURL(backend.URL), anthropicoption.WithMaxRetries(0)))
			adapter := settingsHandler(t, execution.Translate(model, execution.Target{Type: execution.TargetAnthropic}))
			body := `{"model":"alias","max_tokens":128,"messages":[{"role":"user","content":"first  "},{"role":"user","content":[{"type":"text","text":"second"}]}]`
			if tc.tools {
				body += `,"tools":[{"name":"lookup","description":"Look up a public value","input_schema":{"type":"object","properties":{}}}]`
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(body+"}"))
			req.Header.Set("Content-Type", "application/json")
			recorded := httptest.NewRecorder()
			adapter.ServeHTTP(recorded, req)
			require.Equal(t, http.StatusOK, recorded.Code, recorded.Body.String())
			require.Len(t, calls, 1)
			got := <-calls
			assert.Equal(t, "2023-06-01", got.version)
			assert.Equal(t, tc.beta, got.beta)
			assert.JSONEq(t, `[{"role":"user","content":[{"type":"text","text":"first  "},{"type":"text","text":"second"}]}]`, string(got.body["messages"]))
		})
	}
}
