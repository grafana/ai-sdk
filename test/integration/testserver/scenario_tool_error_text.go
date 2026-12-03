package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
)

const (
	toolErrorTextFailure  = "weather backend timeout"
	toolErrorTextRedacted = "redacted"
)

// The tool-error-text scenario fails a tool in the first step. The second step
// answers with the error text it received as the tool result, so a client can
// compare the UI error text with what the model saw.
func init() {
	registerScenario("tool-error-text", handleToolErrorText)
	registerScenario("compatible-blank-tool-error", handleCompatibleBlankToolError)
}

type toolErrorTextModel struct {
	calls int
	input string
}

func (*toolErrorTextModel) SpecificationVersion() string               { return "v4" }
func (*toolErrorTextModel) Provider() string                           { return "test" }
func (*toolErrorTextModel) ModelID() string                            { return "test-tool-error-text" }
func (*toolErrorTextModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (*toolErrorTextModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, nil
}

func (m *toolErrorTextModel) DoStream(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	m.calls++
	stream := make(chan provider.StreamPart, 5)
	if m.calls == 1 {
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "weather-1", ToolName: "weather", Input: `{}`}
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "missing-1", ToolName: "missing", Input: m.input}
		stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}, Usage: &provider.Usage{}}
	} else {
		received := map[string]string{}
		for _, message := range opts.Prompt {
			for _, part := range message.Content {
				if part.Type == provider.ContentPartTypeToolResult && part.Output != nil {
					received[part.ToolCallID] = part.Output.Text
				}
			}
		}
		encoded, err := json.Marshal(received)
		if err != nil {
			return nil, err
		}
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: string(encoded)}
		stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "text-1"}
		stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Usage: &provider.Usage{}}
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleCompatibleBlankToolError(w http.ResponseWriter, r *http.Request) {
	args := ""
	if r.URL.Query().Get("input") == "spaces" {
		args = " \t"
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n",
			fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"missing-1","type":"function","function":{"name":"missing","arguments":%q}}]}}]}`, args),
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
	}))
	defer server.Close()

	model := openaicompatible.New("test", openaicompatible.WithBaseURL(server.URL))
	result := aisdk.StreamText(r.Context(), model,
		aisdk.WithModelMessages(provider.UserText("weather")),
		aisdk.WithTools(aisdk.ToolSet{"weather": {}}),
		aisdk.WithStopWhen(aisdk.StepCountIs(1)))
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func handleToolErrorText(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("mode")
	tools := aisdk.ToolSet{"weather": {Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
		return nil, errors.New(toolErrorTextFailure)
	}}}
	streamOpts := []aisdk.StreamOption{
		aisdk.WithModelMessages(provider.UserText("weather")),
		aisdk.WithTools(tools),
		aisdk.WithStopWhen(aisdk.StepCountIs(2)),
	}
	model := &toolErrorTextModel{input: `{}`}
	if mode == "inactive-blank" {
		model.input = " \t"
	}
	if mode == "inactive" || mode == "inactive-blank" {
		tools["missing"] = aisdk.Tool{Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
			return json.RawMessage(`"inactive tool ran"`), nil
		}}
		streamOpts = append(streamOpts, aisdk.WithActiveTools("weather"))
	}
	result := aisdk.StreamText(r.Context(), model, streamOpts...)
	var opts []aisdk.UIMessageStreamOption
	onError := aisdk.OnUIMessageStreamError(func(error) string { return toolErrorTextRedacted })
	switch mode {
	case "callback":
		opts = append(opts, onError)
	case "callback-unredacted":
		opts = append(opts, onError, aisdk.WithUIMessageStreamRedactToolErrors(false))
	}
	if err := aisdk.WriteUIMessageStream(w, result, opts...); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
