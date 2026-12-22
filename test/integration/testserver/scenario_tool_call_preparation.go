package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("tool-call-preparation", handleToolCallPreparation(false, false, false))
	registerScenario("tool-call-preparation-failed", handleToolCallPreparation(true, false, false))
	registerScenario("tool-call-preparation-static-to-dynamic", handleToolCallPreparation(false, false, true))
	registerScenario("tool-call-preparation-dynamic-to-static", handleToolCallPreparation(false, true, false))
}

type toolCallPreparationModel struct {
	simpleTextModel
	initialDynamic bool
}

func (m toolCallPreparationModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	parts := []provider.StreamPart{
		{Type: provider.PartToolInputStart, ID: "call-1", ToolName: "unavailable", Dynamic: new(m.initialDynamic), Title: "Old tool title"},
		{Type: provider.PartToolInputDelta, ID: "call-1", Delta: `{"value":42}`},
		{Type: provider.PartToolInputEnd, ID: "call-1"},
		{Type: provider.PartToolCall, ToolCallID: "call-1", ToolName: "unavailable", Input: `{"value":42}`},
		{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
	}
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleToolCallPreparation(fail, initialDynamic, finalDynamic bool) http.HandlerFunc {
	toolType := aisdk.UserToolFunction
	if finalDynamic {
		toolType = aisdk.UserToolDynamic
	}
	return func(w http.ResponseWriter, r *http.Request) {
		result := aisdk.StreamText(r.Context(), &toolCallPreparationModel{initialDynamic: initialDynamic},
			aisdk.WithModelMessages(provider.UserText("Look up data.")),
			aisdk.WithTools(aisdk.ToolSet{"lookup": {
				Type: toolType,
				Execute: func(_ context.Context, input json.RawMessage, _ aisdk.ToolExecutionOptions) (json.RawMessage, error) {
					return input, nil
				},
			}}),
			aisdk.WithRepairToolCall(func(context.Context, aisdk.ToolCallRepairOptions) (*aisdk.ToolCallRepairResult, error) {
				return &aisdk.ToolCallRepairResult{ToolName: "lookup", Input: json.RawMessage(`{"value":" fixed "}`)}, nil
			}),
			aisdk.WithRefineToolInput(map[string]aisdk.RefineToolInputFunc{
				"lookup": func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
					if fail {
						return nil, errors.New("refinement failed")
					}
					var parsed struct {
						Value string `json:"value"`
					}
					if err := json.Unmarshal(input, &parsed); err != nil {
						return nil, err
					}
					parsed.Value = strings.TrimSpace(parsed.Value)
					return json.Marshal(parsed)
				},
			}),
		)
		if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}
