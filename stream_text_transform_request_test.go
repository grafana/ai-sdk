package aisdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_TransformStepRequestRetention(t *testing.T) {
	prepared := []provider.Message{provider.UserText("prepared")}
	body := json.RawMessage(`{"provider":true}`)
	replacement := RequestMetadata{
		Body:     json.RawMessage(`{"transformed":true}`),
		Messages: []provider.Message{provider.UserText("transformed")},
	}
	for _, tc := range []struct {
		name     string
		include  *Include
		lateBody bool
	}{
		{name: "default"},
		{name: "body only", include: &Include{RequestBody: true}},
		{name: "body becomes available after first eligible part", include: &Include{RequestBody: true}, lateBody: true},
		{name: "messages only", include: &Include{RequestMessages: true}},
		{name: "body and messages", include: &Include{RequestBody: true, RequestMessages: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"forward", "replace", "replace with pointer"} {
				t.Run(mode, func(t *testing.T) {
					var providerPrompt []provider.Message
					captured := make(chan struct{})
					model := &mockModel{streamFunc: func(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
						providerPrompt = options.Prompt
						request := &provider.RequestMetadata{}
						parts := make(chan provider.StreamPart)
						go func() {
							defer close(parts)
							parts <- provider.StreamPart{Type: provider.PartStreamStart}
							if !tc.lateBody {
								request.Body = body
							}
							parts <- provider.StreamPart{Type: provider.PartPing}
							if tc.lateBody {
								select {
								case <-captured:
									request.Body = body
								case <-ctx.Done():
									return
								}
							}
							parts <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
						}()
						return &provider.StreamResult{Stream: parts, Request: request}, nil
					}}
					var seen, callback *RequestMetadata
					var observed []TextStreamPart
					opts := []StreamOption{
						WithModelMessages(provider.UserText("original")),
						WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) { return &PrepareStepResult{Messages: prepared}, nil }),
						OnStepFinish(func(state OnStepFinishState) { callback = state.Request.forStepStart() }),
						OnChunk(func(state OnChunkState) {
							switch state.Chunk.(type) {
							case StreamStartStep, *StreamStartStep:
								observed = append(observed, state.Chunk)
							}
						}),
						WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
							return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
								if start, ok := part.(StreamStartStep); ok {
									seen = start.Request
									close(captured)
									switch mode {
									case "replace":
										start.Request = &replacement
										part = start
									case "replace with pointer":
										start.Request = &replacement
										part = &start
									}
								}
								emit(part)
								return nil
							}}
						}),
					}
					if tc.include != nil {
						opts = append(opts, WithInclude(*tc.include))
					}
					result := StreamText(t.Context(), model, opts...)
					parts := collectLifecycleParts(result)
					var originalRequest, transformedRequest RequestMetadata
					if tc.include != nil && tc.include.RequestBody {
						if !tc.lateBody {
							originalRequest.Body = body
						}
						transformedRequest.Body = replacement.Body
					}
					if tc.include != nil && tc.include.RequestMessages {
						originalRequest.Messages = prepared
						transformedRequest.Messages = replacement.Messages
					}
					if mode == "forward" {
						transformedRequest = originalRequest
					}
					wantStart := StreamStartStep{Request: transformedRequest.forStepStart()}
					assert.Equal(t, originalRequest.forStepStart(), seen)
					assert.Equal(t, []TextStreamPart{wantStart}, observed)
					require.GreaterOrEqual(t, len(parts), 3)
					assert.Equal(t, wantStart, parts[1])
					assert.IsType(t, StreamPing{}, parts[2])
					require.NoError(t, result.Err())
					require.Len(t, result.Steps(), 1)
					assert.Equal(t, prepared, providerPrompt)
					assert.Equal(t, transformedRequest.forStepStart(), callback)
					assert.Equal(t, transformedRequest, result.Steps()[0].Request)
				})
			}
		})
	}
}
