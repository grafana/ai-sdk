package messages

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_OpenAICompactionStream(t *testing.T) {
	for _, tc := range []struct {
		fixture    string
		compaction bool
	}{
		{fixture: "openai/upstream/compaction", compaction: true},
		{fixture: "anthropic/recorded/simple-text"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			parts := loadFirstProviderStream(t, tc.fixture)
			h := testHandler(t, &fakeModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return streamOf(parts...), nil
			}})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"alias","max_tokens":512,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			body := w.Body.String()
			assert.Contains(t, body, `"type":"text_delta"`)
			if tc.compaction {
				assert.True(t, strings.HasSuffix(body, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"upstream failure\"}}\n\n"), "compaction must end the stream with the fixed upstream error")
				assert.False(t, strings.Contains(body, "event: message_delta\n"), "emitted a terminal usage delta")
				assert.False(t, strings.Contains(body, "event: message_stop\n"), "reported a successful stop")
				assert.False(t, strings.Contains(body, "encryptedContent"), "exposed compaction metadata")
			} else {
				assert.NotContains(t, body, "event: error\n")
				assert.Contains(t, body, `"stop_reason":"end_turn"`)
				assert.Contains(t, body, "event: message_stop\n")
			}
		})
	}
}
