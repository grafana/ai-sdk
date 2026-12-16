package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("stream-transforms", handleStreamTransforms)
	registerScenario("stream-transform-stop", handleStreamTransformStop(true))
	registerScenario("stream-transform-bare-stop", handleStreamTransformStop(false))
}

type streamTransformModel struct{ localPreliminaryModel }

func (streamTransformModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	parts := []provider.StreamPart{
		{Type: provider.PartTextStart, ID: "text-1"},
		{Type: provider.PartTextDelta, ID: "text-1", Delta: "check"},
		{Type: provider.PartPing},
		{Type: provider.PartTextDelta, ID: "text-1", Delta: "ing "},
		{Type: provider.PartTextDelta, ID: "text-1", Delta: "secret"},
		{Type: provider.PartTextEnd, ID: "text-1"},
		{Type: provider.PartToolCall, ToolCallID: "local-1", ToolName: "lookup", Input: `{}`},
		{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
	}
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleStreamTransformStop(sendFinish bool) http.HandlerFunc {
	stop := func(opts aisdk.StreamTextTransformOptions) aisdk.StreamTextTransformer {
		return aisdk.StreamTextTransformer{Transform: func(_ context.Context, part aisdk.TextStreamPart, emit func(aisdk.TextStreamPart)) error {
			if delta, ok := part.(aisdk.StreamTextDelta); ok && delta.Text == "secret" {
				opts.StopStream()
				if sendFinish {
					emit(aisdk.StreamTextEnd{ID: delta.ID})
					reason := provider.FinishReason{Unified: provider.FinishReasonStop}
					emit(aisdk.StreamFinishStep{FinishReason: reason})
					emit(aisdk.StreamFinish{FinishReason: reason})
				}
				return nil
			}
			emit(part)
			return nil
		}}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		result := aisdk.StreamText(r.Context(), streamTransformModel{},
			aisdk.WithModelMessages(provider.UserText("Look up data.")), aisdk.WithStreamTransforms(stop),
		)
		if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}

func handleStreamTransforms(w http.ResponseWriter, r *http.Request) {
	redact := func(aisdk.StreamTextTransformOptions) aisdk.StreamTextTransformer {
		return aisdk.StreamTextTransformer{Transform: func(_ context.Context, part aisdk.TextStreamPart, emit func(aisdk.TextStreamPart)) error {
			switch p := part.(type) {
			case aisdk.StreamTextDelta:
				if p.Text == "secret" {
					return nil
				}
				p.Text = strings.ToUpper(p.Text)
				part = p
			case aisdk.StreamToolResult:
				p.Output = json.RawMessage(`{"status":"redacted"}`)
				part = p
			}
			emit(part)
			return nil
		}}
	}
	result := aisdk.StreamText(r.Context(), streamTransformModel{},
		aisdk.WithModelMessages(provider.UserText("Look up data.")),
		aisdk.WithTools(aisdk.ToolSet{"lookup": {Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
			return json.RawMessage(`{"status":"secret"}`), nil
		}}}),
		aisdk.WithStreamTransforms(redact, aisdk.SmoothStream(aisdk.WithSmoothStreamDelay(0))),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
