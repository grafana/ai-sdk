package v4

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/internal/sse"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
	"github.com/stretchr/testify/require"
)

func TestRuntimeStream_CompatibleEventLimitWithOpenToolInput(t *testing.T) {
	wire := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call","type":"function","function":{"name":"lookup","arguments":"{"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, ":")
		const segmentSize = 1 << 20
		padding := strings.Repeat("x", segmentSize)
		for range sse.DefaultMaxEventSize / segmentSize {
			if _, err := io.WriteString(w, padding); err != nil {
				return
			}
		}
	}))
	defer wire.Close()

	harness := newRuntimeHarness(t, execution.DefaultLimits)
	model := openaicompatible.New("model", openaicompatible.WithBaseURL(wire.URL))
	harness.model.stream = model.DoStream
	response := harness.serve(streamRequest(`{"prompt":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`))
	require.Equal(t, http.StatusOK, response.Code)
	body := response.Body.String()
	requireStreamBodyMatchesSchema(t, body)
	require.Contains(t, body, `"type":"tool-input-start","id":"call"`)
	require.Contains(t, body, `"type":"tool-input-end","id":"call"`)
	require.NotContains(t, body, `"type":"tool-call"`)
	require.Equal(t, 1, strings.Count(body, `"type":"error"`))
	require.Contains(t, body, `"code":"provider_error","retryable":false`)
	require.Contains(t, body, `"type":"finish"`)
	require.Contains(t, body, `"finishReason":{"unified":"error"}`)
}
