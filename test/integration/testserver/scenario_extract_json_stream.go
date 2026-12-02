package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("extract-json-default", handleExtractJSON("default", middleware.ExtractJSONOptions{}))
	registerScenario("extract-json-custom", handleExtractJSON("custom", middleware.ExtractJSONOptions{
		Transform: func(text string) string {
			return strings.TrimSuffix(strings.TrimPrefix(text, "PREFIX"), "SUFFIX")
		},
	}))
}

type extractJSONModel struct {
	simpleTextModel
	parts []provider.StreamPart
}

func (m *extractJSONModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	stream := make(chan provider.StreamPart, len(m.parts)+1)
	for _, part := range m.parts {
		stream <- part
	}
	stream <- provider.StreamPart{
		Type:         provider.PartFinish,
		FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop},
		Usage:        &provider.Usage{},
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleExtractJSON(name string, opts middleware.ExtractJSONOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := os.ReadFile("../../conformance/ui/extract-json/input.json")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var fixtures map[string][]provider.StreamPart
		if err := json.Unmarshal(data, &fixtures); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		model := middleware.WrapLanguageModel(&extractJSONModel{parts: fixtures[name]}, middleware.ExtractJSON(opts))
		result := aisdk.StreamText(r.Context(), model, aisdk.WithModelMessages(provider.UserText("Generate JSON")))
		if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}
