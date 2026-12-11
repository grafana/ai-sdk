package main

import (
	"net/http"
	"net/http/httptest"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
)

func init() { registerScenario("provider-sse-framing", handleProviderSSEFraming) }

func handleProviderSSEFraming(w http.ResponseWriter, r *http.Request) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("\ufeff: keepalive\rdata:{\r" +
			`data:"choices":[{"delta":{"content":"日本 🌷"}}]}` + "\r\r" +
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\r\r" +
			`data: {"choices":[{"delta":{"content":"should be discarded"}}]}`))
	}))
	defer upstream.Close()
	model := openaicompatible.New("test", openaicompatible.WithBaseURL(upstream.URL))
	result := aisdk.StreamText(r.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
