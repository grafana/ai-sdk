package v4

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	openaiprovider "github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
)

type responsesEventLimitTransport struct {
	body io.ReadCloser
}

func (t responsesEventLimitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	_ = req.Body.Close()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       t.body,
		Request:    req,
	}, nil
}

func TestRuntimeStream_ResponsesEventLimitWithOpenText(t *testing.T) {
	const miB = 1 << 20
	const limit = 512 * miB
	const prefix = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}` + "\n\n:"
	const suffix = "\n\n" + `data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"discard me"}` + "\n\n"
	padding := strings.Repeat("x", miB)
	reads := []io.Reader{strings.NewReader(prefix)}
	for range limit/miB + 1 {
		reads = append(reads, strings.NewReader(padding))
	}
	reads = append(reads, strings.NewReader(suffix))
	wireSize := int64(len(prefix) + limit + miB + len(suffix))
	wire := &io.LimitedReader{R: io.MultiReader(reads...), N: wireSize}
	client := &http.Client{Transport: responsesEventLimitTransport{body: io.NopCloser(wire)}}
	model := openaiprovider.NewResponses("test-key", "gpt-5.4", openaiprovider.WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
	limits := execution.DefaultLimits
	limits.StreamIdleDuration = 3 * time.Minute
	harness := newRuntimeHarness(t, limits)
	harness.model.stream = model.DoStream
	response := harness.serve(streamRequest(`{"prompt":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`))
	require.Equal(t, http.StatusOK, response.Code)
	body := response.Body.String()
	requireStreamBodyMatchesSchema(t, body)
	require.Contains(t, body, `"type":"text-start","id":"msg_1"`)
	require.Equal(t, 1, strings.Count(body, `"type":"error"`), body)
	require.Contains(t, body, `"code":"provider_error","retryable":false`)
	require.NotContains(t, body, `"type":"finish"`)
	require.NotContains(t, body, "discard me")
	consumed := wireSize - wire.N
	require.Greater(t, consumed, int64(limit))
	require.Less(t, consumed, int64(limit+miB/2))
}
