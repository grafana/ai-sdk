package grafana

import (
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_RetriesGatewayErrorBeforeOutput(t *testing.T) {
	var calls atomic.Int32
	p := testProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Retry-After-Ms", "0")
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, "data: "+`{"type":"stream-start","warnings":[]}`+"\n\ndata: "+
				`{"type":"error","error":{"message":"overloaded","type":"internal_server_error","code":"overloaded","param":null,"statusCode":503,"retryable":true}}`+"\n\n")
			return
		}
		_, _ = io.WriteString(w, developerEvidenceStream(false))
	})
	model, err := p.LanguageModel("assistant")
	require.NoError(t, err)

	result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))

	assert.Equal(t, "beforeafter", result.Text())
	require.NoError(t, result.Err())
	assert.EqualValues(t, 2, calls.Load())
}
