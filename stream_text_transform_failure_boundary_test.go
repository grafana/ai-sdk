package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_InvocationFailureNotificationBoundary(t *testing.T) {
	conversionErr := errors.New("pre-model conversion failed")
	providerErr := provider.NewAPICallError(provider.APICallErrorOptions{Message: "provider stream error"})
	setupErr := errors.New("model setup failed")
	finish := provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
	observed := provider.StreamPart{Type: provider.PartError, APICallError: providerErr}
	fatal := observed
	fatal.Disposition = provider.StreamFatalFailure
	toolHistory := UIMessage{Role: RoleAssistant, Parts: []Part{ToolInvocationPart{
		ToolCallID: "call", ToolName: "lookup", State: ToolStateOutputAvailable, Input: json.RawMessage(`{}`), Output: json.RawMessage(`42`),
	}}}
	for _, tc := range []struct {
		name        string
		options     []StreamOption
		parts       []provider.StreamPart
		setupErr    error
		wantErr     string
		filteredErr string
		calls       int
		events      int
	}{
		{name: "configuration", options: []StreamOption{WithToolCallConcurrency(0)}, wantErr: "toolCallConcurrency must be >= 1", events: 1},
		{name: "prompt conversion", options: []StreamOption{WithMessages(toolHistory), WithTools(ToolSet{"lookup": {
			ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) { return nil, conversionErr },
		}})}, wantErr: conversionErr.Error(), events: 1},
		{name: "approval resolution", options: []StreamOption{WithModelMessages(provider.NewAssistantMessage(
			provider.ToolCallPart("call", "lookup", json.RawMessage(`{}`)),
			provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "approval", ToolCallID: "call", ToolName: "lookup"},
		), provider.NewToolMessage(provider.ToolApprovalResponsePart("approval", true, "")))}, wantErr: `approved tool "lookup" is not executable`, events: 1},
		{name: "prompt sanitation", options: []StreamOption{WithModelMessages(provider.NewAssistantMessage(
			provider.ToolCallPart("call", "lookup", json.RawMessage(`{}`)),
		))}, wantErr: "tool result is missing", events: 1},
		{name: "part processing", parts: []provider.StreamPart{{Type: provider.PartFile, MediaType: "image/png", Data: &provider.StreamFileData{Type: provider.StreamFileDataTypeURL}}},
			wantErr: "invalid generated file data", calls: 1, events: 1},
		{name: "confirmed provider failure", parts: []provider.StreamPart{fatal, finish}, wantErr: providerErr.Error(), calls: 1, events: 1},
		{name: "tool choice", parts: []provider.StreamPart{finish}, options: []StreamOption{
			WithTools(ToolSet{"lookup": {Description: "lookup"}}), WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceRequired}),
		}, wantErr: "tool choice required", calls: 1, events: 1},
		{name: "recovered provider observation", parts: []provider.StreamPart{observed, finish}, calls: 1, events: 1},
		{name: "provider setup failure", setupErr: setupErr, wantErr: setupErr.Error(), filteredErr: ErrNoOutputGenerated.Error(), calls: 1, events: 1},
		{name: "PrepareStep override", options: []StreamOption{WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{MaxOutputTokens: new(0)}, nil
		})}, wantErr: "maxOutputTokens must be >= 1", filteredErr: ErrNoOutputGenerated.Error(), events: 1},
		{name: "PrepareStep message sanitation", options: []StreamOption{WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{Messages: []provider.Message{provider.NewAssistantMessage(provider.ToolCallPart("call", "lookup", json.RawMessage(`{}`)))}}, nil
		})}, wantErr: "tool result is missing", filteredErr: ErrNoOutputGenerated.Error(), events: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"direct", "filtered"} {
				t.Run(mode, func(t *testing.T) {
					model := streamErrorModel(tc.parts...)
					if tc.setupErr != nil {
						model.streamFunc = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return nil, tc.setupErr }
					}
					callbacks := 0
					opts := append([]StreamOption{WithMaxRetries(0), OnError(func(error) { callbacks++ })}, tc.options...)
					wantErr, wantEvents := tc.wantErr, tc.events
					if mode == "filtered" {
						opts = append(opts, WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
							return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
								if _, ok := part.(StreamError); !ok {
									emit(part)
								}
								return nil
							}}
						}))
						wantEvents = 0
						if tc.filteredErr != "" {
							wantErr = tc.filteredErr
						}
					}
					result := StreamText(t.Context(), model, opts...)
					events := 0
					for _, part := range collectLifecycleParts(result) {
						if _, ok := part.(StreamError); ok {
							events++
						}
					}
					assert.Equal(t, tc.calls, model.callCount)
					assert.Equal(t, wantEvents, events)
					assert.Equal(t, wantEvents, callbacks)
					if wantErr == "" {
						assert.NoError(t, result.Err())
					} else {
						assert.ErrorContains(t, result.Err(), wantErr)
					}
				})
			}
		})
	}
}

func TestStreamText_TransformSuppliedFinishDoesNotConfirmPendingProviderError(t *testing.T) {
	pending := provider.NewAPICallError(provider.APICallErrorOptions{Message: "provider may recover"})
	projectionErr := errors.New("tool result conversion failed")
	finish := provider.FinishReason{Unified: provider.FinishReasonStop}
	for _, tc := range []struct {
		name           string
		stop           bool
		failProjection bool
	}{
		{name: "provider recovers without transform"},
		{name: "transform stops with supplied finish", stop: true},
		{name: "projection fails after stop", stop: true, failProjection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := streamErrorModel(
				provider.StreamPart{Type: provider.PartError, APICallError: pending},
				provider.StreamPart{Type: provider.PartFinish, FinishReason: &finish},
			)
			opts := []StreamOption{WithModelMessages(provider.UserText("hi"))}
			if tc.failProjection {
				opts = append(opts, WithTools(ToolSet{"lookup": {
					ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) { return nil, projectionErr },
				}}))
			}
			if tc.stop {
				opts = append(opts, WithStreamTransforms(func(opts StreamTextTransformOptions) StreamTextTransformer {
					return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if _, ok := part.(StreamError); ok {
							opts.StopStream()
							if tc.failProjection {
								emit(StreamToolResult{ToolCallID: "call", ToolName: "lookup", Output: json.RawMessage(`42`)})
							}
							emit(StreamFinishStep{FinishReason: finish})
							emit(StreamFinish{FinishReason: finish})
							return nil
						}
						emit(part)
						return nil
					}}
				}))
			}
			result := StreamText(t.Context(), model, opts...)
			parts := collectLifecycleParts(result)
			assert.Equal(t, 1, model.callCount)
			if tc.failProjection {
				assert.ErrorIs(t, result.Err(), projectionErr)
				assert.Empty(t, result.Steps())
				assert.IsType(t, StreamError{}, parts[len(parts)-1])
				return
			}
			assert.NoError(t, result.Err())
			require.Len(t, result.Steps(), 1)
			assert.Equal(t, finish, result.FinishReason())
			assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
		})
	}
}
