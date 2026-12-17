package messages

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_CustomStreamOutput(t *testing.T) {
	for _, tc := range []struct {
		fixture    string
		allowed    bool
		compaction bool
	}{
		{fixture: "openai/upstream/compaction", compaction: true},
		{fixture: "anthropic/upstream/fallback", allowed: true},
		{fixture: "anthropic/recorded/simple-text", allowed: true},
		{fixture: "unknown-custom-kind"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			var parts []provider.StreamPart
			if tc.fixture == "unknown-custom-kind" {
				parts = []provider.StreamPart{{Type: provider.PartCustom, Kind: "test.unrepresented"}, finish(provider.FinishReasonStop)}
			} else {
				parts = loadFirstProviderStream(t, tc.fixture)
			}
			h := testHandler(t, &fakeModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return streamOf(parts...), nil
			}})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"alias","max_tokens":512,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			body := w.Body.String()
			if tc.allowed {
				assert.Contains(t, body, `"type":"text_delta"`)
				assert.NotContains(t, body, "event: error\n")
				assert.Contains(t, body, `"stop_reason":"end_turn"`)
				assert.Contains(t, body, "event: message_stop\n")
				return
			}
			assert.True(t, strings.HasSuffix(body, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"upstream failure\"}}\n\n"), "unsupported custom output must fail with the fixed upstream error")
			assert.False(t, strings.Contains(body, "event: message_delta\n"), "emitted a terminal usage delta")
			assert.False(t, strings.Contains(body, "event: message_stop\n"), "reported a successful stop")
			if tc.compaction {
				assert.Contains(t, body, `"type":"text_delta"`)
				var meta struct {
					ItemID           string `json:"itemId"`
					EncryptedContent string `json:"encryptedContent"`
				}
				for _, part := range parts {
					if part.Type == provider.PartCustom && part.Kind == "openai.compaction" {
						require.NoError(t, json.Unmarshal(part.ProviderMetadata["openai"], &meta))
						break
					}
				}
				require.NotEmpty(t, meta.ItemID)
				require.NotEmpty(t, meta.EncryptedContent)
				assert.False(t, strings.Contains(body, meta.ItemID), "exposed the compaction item ID")
				assert.False(t, strings.Contains(body, meta.EncryptedContent), "exposed encrypted continuation state")
			}
		})
	}
}
