package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() { registerScenario("application-tool-metadata", handleApplicationToolMetadata) }

type applicationToolMetadataModel struct{}

func (*applicationToolMetadataModel) SpecificationVersion() string               { return "v4" }
func (*applicationToolMetadataModel) Provider() string                           { return "test" }
func (*applicationToolMetadataModel) ModelID() string                            { return "application-tool-metadata" }
func (*applicationToolMetadataModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (*applicationToolMetadataModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, nil
}
func (*applicationToolMetadataModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	ch := make(chan provider.StreamPart, 17)
	for _, name := range []string{"success", "failure", "invalid", "plain"} {
		input := `{}`
		if name == "invalid" {
			input = `{`
		}
		ch <- provider.StreamPart{Type: provider.PartToolInputStart, ID: name, ToolName: name}
		ch <- provider.StreamPart{Type: provider.PartToolInputDelta, ID: name, Delta: input}
		ch <- provider.StreamPart{Type: provider.PartToolInputEnd, ID: name}
		ch <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: name, ToolName: name, Input: input}
	}
	ch <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
	close(ch)
	return &provider.StreamResult{Stream: ch}, nil
}
func handleApplicationToolMetadata(w http.ResponseWriter, r *http.Request) {
	metadata := json.RawMessage(`{"clientName":"test-mcp","nested":{"version":1}}`)
	success := func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
		return json.RawMessage(`"ok"`), nil
	}
	result := aisdk.StreamText(r.Context(), &applicationToolMetadataModel{}, aisdk.WithTools(aisdk.ToolSet{
		"success": {Type: aisdk.UserToolDynamic, Metadata: metadata, Execute: success},
		"failure": {Metadata: metadata, Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
			return nil, errors.New("failed")
		}},
		"invalid": {Metadata: metadata, Execute: success},
		"plain":   {Execute: success},
	}))
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
