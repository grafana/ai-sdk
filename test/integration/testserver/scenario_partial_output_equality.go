package main

import (
	"context"
	"net/http"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/output"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("partial-output-equality", handlePartialOutputEquality)
}

type partialOutputEqualityModel struct{ simpleTextModel }

func (*partialOutputEqualityModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	const id = "text-1"
	parts := []provider.StreamPart{
		{Type: provider.PartTextStart, ID: id},
		{Type: provider.PartTextDelta, ID: id, Delta: `{"n":9007199254740992`},
		{Type: provider.PartTextDelta, ID: id, Delta: `,"n":9007199254740993`},
		{Type: provider.PartTextStart, ID: "text-2"},
		{Type: provider.PartTextDelta, ID: "text-2", Delta: "note"},
		{Type: provider.PartTextEnd, ID: "text-2"},
		{Type: provider.PartTextDelta, ID: id, Delta: `}`},
		{Type: provider.PartTextEnd, ID: id},
		{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	}
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handlePartialOutputEquality(w http.ResponseWriter, r *http.Request) {
	result := aisdk.StreamText(r.Context(), &partialOutputEqualityModel{},
		aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(output.JSON()))
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
