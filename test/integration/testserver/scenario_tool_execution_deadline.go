package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("tool-execution-deadline", handleToolExecutionDeadline)
}

func handleToolExecutionDeadline(w http.ResponseWriter, r *http.Request) {
	result := aisdk.StreamText(r.Context(), localPreliminaryModel{},
		aisdk.WithModelMessages(provider.UserText("Look up data.")),
		aisdk.WithTimeout(aisdk.TimeoutConfig{Total: 3 * time.Second, Tool: 250 * time.Millisecond}),
		aisdk.WithTools(aisdk.ToolSet{"lookup": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, _ aisdk.ToolExecutionOptions, emit func(json.RawMessage) error) error {
			if err := emit(json.RawMessage(`{"status":"loading"}`)); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}}}),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
