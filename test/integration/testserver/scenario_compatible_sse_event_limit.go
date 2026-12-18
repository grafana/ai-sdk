package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
)

func init() { registerScenario("compatible-sse-event-limit", handleCompatibleSSEEventLimit) }

func handleCompatibleSSEEventLimit(w http.ResponseWriter, r *http.Request) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"before the limit\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"too large\"}}]}")
		const segmentSize = 1 << 20
		padding := strings.Repeat(" ", segmentSize)
		for range sse.DefaultMaxEventSize / segmentSize {
			if _, err := io.WriteString(w, padding); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, "\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
	}))
	defer upstream.Close()

	model := openaicompatible.New("test", openaicompatible.WithBaseURL(upstream.URL))
	result := aisdk.StreamText(r.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))
	if err := aisdk.WriteUIMessageStream(w, result, aisdk.OnUIMessageStreamError(func(err error) string {
		if errors.Is(err, sse.ErrEventTooLarge) {
			return "Provider event exceeded the size limit"
		}
		return "Unexpected stream error"
	})); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
