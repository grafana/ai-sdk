package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("stream-transforms", handleStreamTransforms)
	registerScenario("stream-transform-stop", handleStreamTransformStop(true))
	registerScenario("stream-transform-paced-finish", handleStreamTransformPacedFinish)
	registerScenario("stream-transform-bare-stop", handleStreamTransformStop(false))
	registerScenario("stream-transform-setup-abort", handleStreamTransformSetupFailure(false))
	registerScenario("stream-transform-continuation-filtered", handleStreamTransformSetupFailure(true))
	registerScenario("ui-stream-error-recovered-transformed", handleStreamTransformRecoveredError)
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

type streamTransformSetupModel struct {
	localPreliminaryModel
	firstStep  bool
	diagnostic *provider.APICallError
}

func (m *streamTransformSetupModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	if !m.firstStep {
		return nil, errors.New("test model setup failed")
	}
	m.firstStep = false
	stream := make(chan provider.StreamPart, 3)
	stream <- provider.StreamPart{Type: provider.PartError, APICallError: m.diagnostic}
	stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "local-1", ToolName: "lookup", Input: `{}`}
	stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleStreamTransformSetupFailure(completeFirstStep bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancelCause(r.Context())
		defer cancel(nil)
		diagnostic := provider.NewAPICallError(provider.APICallErrorOptions{Message: "recovered first-step error"})
		transform := func(aisdk.StreamTextTransformOptions) aisdk.StreamTextTransformer {
			var buffered aisdk.TextStreamPart
			return aisdk.StreamTextTransformer{
				Transform: func(ctx context.Context, part aisdk.TextStreamPart, emit func(aisdk.TextStreamPart)) error {
					switch p := part.(type) {
					case aisdk.StreamError:
						if !completeFirstStep {
							cancel(errors.New("setup canceled by transform"))
							return ctx.Err()
						}
						if p.Error == diagnostic {
							buffered = p
						}
					default:
						emit(part)
					}
					return nil
				},
				Flush: func(_ context.Context, emit func(aisdk.TextStreamPart)) error {
					if buffered != nil {
						emit(buffered)
					}
					return nil
				},
			}
		}
		result := aisdk.StreamText(ctx, &streamTransformSetupModel{firstStep: completeFirstStep, diagnostic: diagnostic},
			aisdk.WithModelMessages(provider.UserText("Look up data.")), aisdk.WithStreamTransforms(transform),
			aisdk.WithMaxRetries(0), aisdk.WithStopWhen(aisdk.StepCountIs(2)),
			aisdk.WithTools(aisdk.ToolSet{"lookup": {Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`{"status":"done"}`), nil
			}}}),
		)
		if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}

func handleStreamTransformRecoveredError(w http.ResponseWriter, r *http.Request) {
	transform := func(aisdk.StreamTextTransformOptions) aisdk.StreamTextTransformer {
		return aisdk.StreamTextTransformer{Transform: func(_ context.Context, part aisdk.TextStreamPart, emit func(aisdk.TextStreamPart)) error {
			if _, ok := part.(aisdk.StreamError); ok {
				part = aisdk.StreamError{Error: errors.New("redacted provider error")}
			}
			emit(part)
			return nil
		}}
	}
	result := aisdk.StreamText(r.Context(), &uiStreamErrorModel{partial: "recovered"},
		aisdk.WithModelMessages(provider.UserText("recover")), aisdk.WithStreamTransforms(transform),
	)
	if err := aisdk.WriteUIMessageStream(w, result, aisdk.OnUIMessageStreamError(func(err error) string { return err.Error() })); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func handleStreamTransformPacedFinish(w http.ResponseWriter, r *http.Request) {
	result := aisdk.StreamText(r.Context(), &simpleTextModel{ping: true},
		aisdk.WithModelMessages(provider.UserText("hello")),
		aisdk.WithTimeout(aisdk.TimeoutConfig{Chunk: 150 * time.Millisecond}),
		aisdk.WithStreamTransforms(aisdk.SmoothStream(aisdk.WithSmoothStreamDelay(350*time.Millisecond))),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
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
