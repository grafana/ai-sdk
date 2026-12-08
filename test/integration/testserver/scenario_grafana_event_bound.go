package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/grafana"
)

func init() {
	registerScenario("grafana-event-bound", handleGrafanaEventBound)
}

func handleGrafanaEventBound(w http.ResponseWriter, r *http.Request) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"stream-start\",\"warnings\":[]}\n\ndata: {\"type\":\"text-start\",\"id\":\"a\"}\n\ndata: {\"type\":\"text-delta\",\"id\":\"a\",\"delta\":\"before the limit\"}\n\ndata: {\"type\":\"text-end\",\"id\":\"a\"}\n\ndata: {\"type\":\"raw\",\"rawValue\":\"")
		chunk := strings.Repeat("x", 1<<20)
		for range 64 {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
		_, _ = fmt.Fprint(w, "\"}\n\ndata: {\"type\":\"finish\",\"finishReason\":{\"unified\":\"stop\"},\"usage\":{\"inputTokens\":{},\"outputTokens\":{}}}\n\n")
	}))
	defer peer.Close()
	client, err := grafana.NewWithAccessToken(grafana.AccessTokenConfig{BaseURL: peer.URL, AccessToken: "synthetic"})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	model, err := client.LanguageModel("event-bound")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	result := aisdk.StreamText(r.Context(), model, aisdk.WithModelMessages(provider.UserText("stream")))
	if err := aisdk.WriteUIMessageStream(w, result,
		aisdk.OnUIMessageStreamError(func(error) string { return "Gateway event exceeded the fixed limit" }),
	); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
