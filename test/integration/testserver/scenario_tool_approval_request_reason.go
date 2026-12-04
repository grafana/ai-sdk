package main

import (
	"encoding/json"
	"net/http"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("tool-approval-request-reason", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Reason string `json:"reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		result := aisdk.StreamText(r.Context(), effectiveToolChoiceModel{callName: "transfer"},
			aisdk.WithModelMessages(provider.UserText("transfer")),
			aisdk.WithTools(aisdk.ToolSet{"transfer": {}}),
			aisdk.WithGenerateID(func() string { return "approval-1" }),
			aisdk.WithToolApproval(aisdk.ToolApprovalMap{"transfer": aisdk.ApprovalPolicy(aisdk.ToolApprovalUserApproval, input.Reason)}),
		)
		stream := result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }))
		if err := aisdk.PipeUIMessageStreamToResponse(w, stream); err != nil && r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
}
