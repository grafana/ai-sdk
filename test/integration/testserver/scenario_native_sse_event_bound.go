package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
)

func init() { registerScenario("native-sse-large-startup-event", handleNativeSSELargeStartupEvent) }

func handleNativeSSELargeStartupEvent(w http.ResponseWriter, r *http.Request) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]},"padding":"`)
		_, _ = io.WriteString(w, strings.Repeat("A", 1<<20))
		_, _ = io.WriteString(w, "\"}\n\n"+
			`data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"accepted"}`+"\n\n"+
			`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"accepted","annotations":[]}]}}`+"\n\n"+
			`data: {"type":"response.completed","response":{"id":"resp_large","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30}}}`+"\n\n")
	}))
	defer upstream.Close()
	model := openai.NewResponses("test-key", "gpt-5.4", openai.WithRequestOptions(option.WithBaseURL(upstream.URL), option.WithHTTPClient(upstream.Client()), option.WithMaxRetries(0)))
	result := aisdk.StreamText(r.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")), aisdk.WithMaxRetries(0))
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
