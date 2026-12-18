package aisdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStepRequest_DefaultDoesNotRetainProviderBody(t *testing.T) {
	const body = `{"inlineData":"YXNkZg=="}`
	raw := json.RawMessage(`{"raw":true}`)
	request := &provider.RequestMetadata{Body: json.RawMessage(body)}
	model := &mockModel{streamFunc: func(_ context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
		assert.True(t, options.IncludeRawChunks)
		parts := projectionParts(
			provider.StreamPart{Type: provider.PartRaw, RawValue: raw},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		)
		return &provider.StreamResult{Stream: parts, Request: request}, nil
	}}
	var middlewareResult *provider.StreamResult
	wrapped := middleware.WrapLanguageModel(model, middleware.Middleware{WrapStream: func(ctx context.Context, params middleware.WrapStreamParams) (*provider.StreamResult, error) {
		result, err := params.DoStream(ctx)
		middlewareResult = result
		return result, err
	}})

	result := StreamText(t.Context(), wrapped, WithModelMessages(provider.UserText("hello")), WithIncludeRawChunks())
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	require.Len(t, parts, 5)
	require.IsType(t, StreamStartStep{}, parts[1])
	assert.Nil(t, parts[1].(StreamStartStep).Request)
	assert.Equal(t, StreamRaw{RawValue: raw}, parts[2])
	require.Len(t, result.Steps(), 1)
	assert.Nil(t, result.Steps()[0].Request.Body)
	require.NotNil(t, middlewareResult)
	require.Same(t, request, middlewareResult.Request)
	assert.JSONEq(t, body, string(middlewareResult.Request.Body))

	retained := StreamText(t.Context(), wrapped, WithModelMessages(provider.UserText("hello")), WithIncludeRawChunks(), WithInclude(Include{RequestBody: true, RequestMessages: true}))
	retainedParts := collectLifecycleParts(retained)
	require.NoError(t, retained.Err())
	require.Len(t, retainedParts, len(parts))
	start, ok := retainedParts[1].(StreamStartStep)
	require.True(t, ok)
	require.NotNil(t, start.Request)
	assert.Equal(t, request.Body, start.Request.Body)
	assert.Equal(t, []provider.Message{provider.UserText("hello")}, start.Request.Messages)
	assert.Equal(t, StreamRaw{RawValue: raw}, retainedParts[2])

	uiTypes := []UIMessageChunk{{Type: ChunkStart}, {Type: ChunkStartStep}, {Type: ChunkFinishStep}, {Type: ChunkFinish, FinishReason: "stop"}}
	for _, fullStream := range [][]TextStreamPart{parts, retainedParts} {
		var chunks []UIMessageChunk
		for _, part := range fullStream {
			chunks = append(chunks, translateToChunks(part, buildUIMessageStreamConfig(nil))...)
		}
		assert.Equal(t, uiTypes, chunks)
	}
}

func TestStepRequest_Include(t *testing.T) {
	body := json.RawMessage(`{"payload":"outbound"}`)
	message := provider.UserText("hello")
	for _, tc := range []struct {
		name    string
		include Include
	}{
		{name: "default"},
		{name: "body only", include: Include{RequestBody: true}},
		{name: "messages only", include: Include{RequestMessages: true}},
		{name: "both", include: Include{RequestBody: true, RequestMessages: true}},
	} {
		for _, entry := range []string{"stream", "generate", "agent stream", "agent generate"} {
			t.Run(tc.name+"/"+entry, func(t *testing.T) {
				model := &mockModel{streamFunc: func(_ context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
					assert.Equal(t, []provider.Message{message}, options.Prompt)
					assert.False(t, options.IncludeRawChunks)
					return &provider.StreamResult{Stream: finishStreamParts(), Request: &provider.RequestMetadata{Body: body}}, nil
				}}
				prompt := WithModelMessages(message)
				streamOptions := []StreamOption{prompt}
				generateOptions := []GenerateOption{prompt}
				agentOptions := []Option{prompt}
				want := RequestMetadata{}
				if tc.include != (Include{}) {
					include := WithInclude(tc.include)
					streamOptions = append(streamOptions, include)
					generateOptions = append(generateOptions, include)
					agentOptions = append(agentOptions, include)
				}
				if tc.include.RequestBody {
					want.Body = body
				}
				if tc.include.RequestMessages {
					want.Messages = []provider.Message{message}
				}
				var stream *StreamTextResult
				var generated *GenerateTextResult
				var err error
				switch entry {
				case "stream":
					stream = StreamText(t.Context(), model, streamOptions...)
				case "generate":
					generated, err = GenerateText(t.Context(), model, generateOptions...)
				case "agent stream":
					stream = NewToolLoopAgent(model).Stream(t.Context(), WithAgentOptions(agentOptions...))
				case "agent generate":
					generated, err = NewToolLoopAgent(model).Generate(t.Context(), WithAgentOptions(agentOptions...))
				}
				require.NoError(t, err)
				var steps []StepResult
				if stream != nil {
					parts := collectLifecycleParts(stream)
					require.NoError(t, stream.Err())
					require.Len(t, parts, 4)
					require.IsType(t, StreamStartStep{}, parts[1])
					start := parts[1].(StreamStartStep)
					if tc.include == (Include{}) {
						assert.Nil(t, start.Request)
					} else {
						assert.Equal(t, &want, start.Request)
					}
					steps = stream.Steps()
				} else {
					steps = generated.Steps
				}
				require.Len(t, steps, 1)
				assert.Equal(t, want, steps[0].Request)
				assert.Equal(t, 1, model.callCount)
			})
		}
	}
}

func TestStepRequest_BodyAvailableAtStepStart(t *testing.T) {
	body := json.RawMessage(`{"payload":"outbound"}`)
	model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		request := &provider.RequestMetadata{}
		stream := make(chan provider.StreamPart)
		go func() {
			defer close(stream)
			select {
			case stream <- provider.StreamPart{Type: provider.PartStreamStart}:
			case <-ctx.Done():
				return
			}
			request.Body = body
			select {
			case stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}:
			case <-ctx.Done():
			}
		}()
		return &provider.StreamResult{Stream: stream, Request: request}, nil
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hello")), WithInclude(Include{RequestBody: true}))
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	require.Len(t, parts, 4)
	start, ok := parts[1].(StreamStartStep)
	require.True(t, ok)
	require.Len(t, result.Steps(), 1)
	assert.Equal(t, &RequestMetadata{Body: body}, start.Request)
	assert.Equal(t, body, result.Steps()[0].Request.Body)
}

func TestStepRequest_UnavailableBody(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request *provider.RequestMetadata
	}{
		{name: "no metadata"},
		{name: "empty body", request: &provider.RequestMetadata{Body: json.RawMessage{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: finishStreamParts(), Request: tc.request}, nil
			}}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hello")), WithInclude(Include{RequestBody: true}))
			parts := collectLifecycleParts(result)
			require.NoError(t, result.Err())
			require.Len(t, parts, 4)
			start, ok := parts[1].(StreamStartStep)
			require.True(t, ok)
			assert.Nil(t, start.Request)
			require.Len(t, result.Steps(), 1)
			assert.Equal(t, RequestMetadata{}, result.Steps()[0].Request)
		})
	}
}

func TestStepRequest_PreparedMessagesAndContinuation(t *testing.T) {
	file := provider.FilePart("image/png", provider.BytesDataContent([]byte{1, 2}))
	prepared := provider.NewUserMessage(provider.TextPart("prepared"), file)
	sourceMessages := []provider.Message{prepared}
	result := StreamText(t.Context(), projectionModel(),
		WithModelMessages(provider.UserText("original")), WithTools(projectionTools(t)), WithStopWhen(StepCountIs(2)),
		WithInclude(Include{RequestMessages: true}),
		WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			if state.StepNumber == 0 {
				return &PrepareStepResult{Messages: sourceMessages}, nil
			}
			sourceMessages[0] = provider.UserText("source replaced")
			state.Messages[0].Content[0] = provider.TextPart("second step")
			state.Messages[0].Content[1].Data.Bytes[0] = 3
			return nil, nil
		}),
	)
	var starts []*RequestMetadata
	for part := range result.FullStream() {
		if start, ok := part.(StreamStartStep); ok {
			starts = append(starts, start.Request)
		}
	}
	require.NoError(t, result.Err())
	require.Len(t, starts, 2)
	steps := result.Steps()
	require.Len(t, steps, 2)
	assert.Equal(t, &steps[0].Request, starts[0])
	assert.Equal(t, &steps[1].Request, starts[1])
	assert.Nil(t, steps[0].Request.Body)
	require.Len(t, steps[0].Request.Messages, 1)
	assert.Equal(t, "prepared", steps[0].Request.Messages[0].Content[0].Text)
	assert.Equal(t, []byte{1, 2}, steps[0].Request.Messages[0].Content[1].Data.Bytes)
	assert.Equal(t, append([]provider.Message{prepared}, steps[0].Response.Messages...), steps[1].Request.Messages)
	assert.Same(t, &steps[0].Request.Messages[0], &starts[0].Messages[0])
}

func TestStepRequest_SnapshotsBeforeProviderNormalizationAndMiddleware(t *testing.T) {
	toolResult := &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "ok"}
	prepared := []provider.Message{
		provider.NewAssistantMessage(
			provider.ToolCallPart("a", "lookup", json.RawMessage(`{}`)),
			provider.ToolCallPart("b", "lookup", json.RawMessage(`{}`)),
		),
		provider.NewToolMessage(provider.ToolResultPart("a", "lookup", toolResult)),
		provider.NewToolMessage(provider.ToolResultPart("b", "lookup", toolResult)),
		provider.UserText("prepared"),
	}
	var providerPrompt []provider.Message
	model := &mockModel{streamFunc: func(_ context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
		providerPrompt = options.Prompt
		return &provider.StreamResult{Stream: finishStreamParts()}, nil
	}}
	wrapped := middleware.WrapLanguageModel(model, middleware.Middleware{TransformParams: func(_ context.Context, input middleware.TransformParamsInput) (provider.CallOptions, error) {
		last := &input.Params.Prompt[len(input.Params.Prompt)-1]
		last.Content[0].Text = "rewritten by middleware"
		return input.Params, nil
	}})
	result := StreamText(t.Context(), wrapped,
		WithModelMessages(provider.UserText("original")), WithInstructions("instructions"),
		WithAllowSystemInMessages(true), WithInclude(Include{RequestMessages: true}),
		WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{Messages: append([]provider.Message{state.Messages[0]}, prepared...)}, nil
		}),
	)
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	require.Len(t, providerPrompt, 4)
	assert.Len(t, providerPrompt[2].Content, 2)
	assert.Equal(t, "rewritten by middleware", providerPrompt[3].Content[0].Text)

	require.Len(t, parts, 4)
	start, ok := parts[1].(StreamStartStep)
	require.True(t, ok)
	require.NotNil(t, start.Request)
	require.Len(t, result.Steps(), 1)
	for _, request := range []RequestMetadata{*start.Request, result.Steps()[0].Request} {
		require.Len(t, request.Messages, 5)
		assert.Equal(t, provider.NewSystemMessage("instructions"), request.Messages[0])
		assert.Equal(t, "a", request.Messages[2].Content[0].ToolCallID)
		assert.Equal(t, "b", request.Messages[3].Content[0].ToolCallID)
		assert.Equal(t, provider.UserText("prepared"), request.Messages[4])
	}
}

func TestStepRequest_AgentOverridesRetentionForOneCall(t *testing.T) {
	model := &mockModel{streamFunc: func(_ context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: finishStreamParts(), Request: &provider.RequestMetadata{Body: json.RawMessage(`{}`)}}, nil
	}}
	agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithInclude(Include{RequestBody: true})))
	prompt := WithAgentPrompt("hello")
	stream := agent.Stream(t.Context(), prompt, WithAgentOptions(WithInclude(Include{RequestMessages: true})))
	collectLifecycleParts(stream)
	require.NoError(t, stream.Err())
	require.Len(t, stream.Steps(), 1)
	assert.Equal(t, RequestMetadata{Messages: []provider.Message{provider.UserText("hello")}}, stream.Steps()[0].Request)

	cleared, err := agent.Generate(t.Context(), prompt, WithAgentOptions(WithInclude(Include{})))
	require.NoError(t, err)
	require.Len(t, cleared.Steps, 1)
	assert.Equal(t, RequestMetadata{}, cleared.Steps[0].Request)

	inherited, err := agent.Generate(t.Context(), prompt)
	require.NoError(t, err)
	require.Len(t, inherited.Steps, 1)
	assert.Equal(t, RequestMetadata{Body: json.RawMessage(`{}`)}, inherited.Steps[0].Request)
}
