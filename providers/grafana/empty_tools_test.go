package grafana

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_EmptyToolsRequest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tools  aisdk.ToolSet
		active []string
	}{
		{name: "empty", tools: aisdk.ToolSet{}},
		{name: "fully filtered", tools: aisdk.ToolSet{"weather": {}}, active: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				requests <- string(body)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"finish\",\"finishReason\":{\"unified\":\"stop\"},\"usage\":{\"inputTokens\":{},\"outputTokens\":{}}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			p, err := NewWithAccessToken(AccessTokenConfig{AccessToken: "test-token", BaseURL: server.URL})
			require.NoError(t, err)
			model, err := p.LanguageModel("test-model")
			require.NoError(t, err)
			opts := []aisdk.StreamOption{aisdk.WithModelMessages(provider.UserText("hello")), aisdk.WithTools(tc.tools), aisdk.WithMaxRetries(0)}
			if tc.active != nil {
				opts = append(opts, aisdk.WithActiveTools(tc.active...))
			}
			result := aisdk.StreamText(t.Context(), model, opts...)
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			assert.JSONEq(t, `{"prompt":[{"role":"user","content":[{"type":"text","text":"hello"}]}],"toolChoice":{"type":"auto"}}`, <-requests)
		})
	}
}
