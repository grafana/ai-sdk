package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
)

func init() { registerScenario("provider-interruption", handleProviderInterruption) }

func handleProviderInterruption(w http.ResponseWriter, r *http.Request) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{\"city\":\"Paris\"}"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","status":"completed","arguments":"{\"city\":\"Paris\"}"}}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":1,"content_index":0,"item_id":"msg_1","delta":"Partial answer"}`,
		} {
			if _, err := fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()

	type input struct {
		City string `json:"city"`
	}
	lookup, err := aisdk.TypedTool(aisdk.TypedToolDef[input, string]{
		Name: "lookup",
		Execute: func(_ context.Context, in input, _ aisdk.ToolExecutionOptions) (string, error) {
			return in.City, nil
		},
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	model := openai.NewResponses("test-key", "gpt-4o", openai.WithRequestOptions(option.WithBaseURL(upstream.URL), option.WithHTTPClient(upstream.Client()), option.WithMaxRetries(0)))
	result := aisdk.StreamText(r.Context(), model,
		aisdk.WithModelMessages(provider.UserText("Look up the weather.")),
		aisdk.WithTools(aisdk.ToolSet{"lookup": lookup}),
		aisdk.WithStopWhen(aisdk.StepCountIs(3)),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
