package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_TransformStopsWaitingTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var sourceCtx context.Context
	model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		sourceCtx = ctx
		return &provider.StreamResult{Stream: projectionParts(
			provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "a", ToolName: "early", Input: `{}`},
			provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "b", ToolName: "waiting", Input: `{}`},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
		)}, nil
	}}
	waiting := make(chan struct{})
	var laterExecutions int
	tools := ToolSet{
		"early": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions, emit func(json.RawMessage) error) error {
			select {
			case <-waiting:
				return emit(json.RawMessage(`"early"`))
			case <-ctx.Done():
				return ctx.Err()
			}
		}},
		"waiting": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			laterExecutions++
			return nil, nil
		}},
	}
	transform := func(opts StreamTextTransformOptions) StreamTextTransformer {
		return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
			emit(part)
			if result, ok := part.(StreamToolResult); ok && result.Preliminary {
				opts.StopStream()
			}
			return nil
		}}
	}
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), WithTools(tools), WithStreamTransforms(transform),
		OnToolCallStart(func(state OnToolCallStartState) {
			if state.ToolCall.ToolCallID == "b" {
				close(waiting)
				<-sourceCtx.Done()
			}
		}),
	)
	parts := collectLifecycleParts(result)
	require.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
	assert.Zero(t, laterExecutions)
	assert.IsType(t, StreamToolResult{}, parts[len(parts)-1])
}

func TestStreamText_TransformIndependentFinish(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("hi")}, nil
	}}
	var currentFinish provider.FinishReason
	transform := func(StreamTextTransformOptions) StreamTextTransformer {
		return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
			switch p := part.(type) {
			case StreamFinishStep:
				usage := *p.Usage
				usage.OutputTokens.Total = new(*usage.OutputTokens.Total + 100)
				p.Usage = &usage
				p.FinishReason.Unified = provider.FinishReasonLength
				part = p
			case StreamFinish:
				currentFinish = p.FinishReason
				usage := *p.TotalUsage
				usage.OutputTokens.Total = new(*usage.OutputTokens.Total + 10)
				p.TotalUsage = &usage
				p.FinishReason.Unified = provider.FinishReasonContentFilter
				part = p
			}
			emit(part)
			return nil
		}}
	}
	var ended OnFinishState
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithStreamTransforms(transform),
		OnFinish(func(state OnFinishState) { ended = state }))
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	assert.Equal(t, provider.FinishReasonStop, currentFinish.Unified)
	assert.Equal(t, provider.FinishReasonContentFilter, result.FinishReason().Unified)
	assert.Equal(t, 15, *result.TotalUsage().OutputTokens.Total)
	assert.Equal(t, result.TotalUsage(), ended.TotalUsage)
	step := result.Steps()[0]
	assert.Equal(t, provider.FinishReasonLength, step.FinishReason.Unified)
	assert.Equal(t, step.FinishReason, ended.FinishReason)
	assert.Equal(t, 105, *step.Usage.OutputTokens.Total)
	finish, ok := parts[len(parts)-1].(StreamFinish)
	require.True(t, ok)
	assert.Equal(t, result.FinishReason(), finish.FinishReason)
}

func TestStreamText_TransformStructuredOutputMetadata(t *testing.T) {
	first := provider.ProviderMetadata{"test": json.RawMessage(`{"value":"first"}`)}
	latest := provider.ProviderMetadata{"test": json.RawMessage(`{"value":"latest"}`)}
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: projectionParts(
			provider.StreamPart{Type: provider.PartTextStart, ID: "t1"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "{", ProviderMetadata: first},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", ProviderMetadata: latest},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "}"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "t1"},
			provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		)}, nil
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithOutput(&transformTestOutput{}),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }))
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	assert.Contains(t, parts, StreamTextDelta{ID: "t1", ProviderMetadata: latest})
	assert.Contains(t, parts, StreamTextDelta{ID: "t1", Text: "{}", ProviderMetadata: latest})
	assert.Equal(t, []ContentPart{TextContent{Text: "{}", ProviderMetadata: latest}}, result.Content())
}

func TestStreamText_TransformCancelFromFinishChunk(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	var finished, aborted bool
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }),
		OnChunk(func(s OnChunkState) {
			if _, ok := s.Chunk.(StreamFinish); ok {
				cancel()
			}
		}),
		OnFinish(func(OnFinishState) { finished = true }),
		OnAbort(func(OnAbortState) { aborted = true }),
	)
	parts := collectLifecycleParts(result)
	assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
	assert.False(t, finished)
	assert.True(t, aborted)
	assert.Equal(t, "done", result.Text())
}

func TestStreamText_TransformApprovalResume(t *testing.T) {
	var prompt []provider.Message
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		prompt = opts.Prompt
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	var executions int
	tools := ToolSet{"echo": {
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return json.RawMessage(`"original"`), nil
		},
	}}
	result := StreamText(t.Context(), model,
		WithModelMessages(provider.NewAssistantMessage(
			provider.ToolCallPart("c1", "echo", json.RawMessage(`{}`)),
			provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "a1", ToolCallID: "c1", ToolName: "echo"},
		), provider.NewToolMessage(provider.ToolApprovalResponsePart("a1", true, ""))),
		WithTools(tools), WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				if toolResult, ok := part.(StreamToolResult); ok {
					toolResult.Output = json.RawMessage(`"rewritten"`)
					part = toolResult
				}
				emit(part)
				return nil
			}}
		}),
	)
	parts := collectLifecycleParts(result)
	require.NoError(t, result.Err())
	assert.Equal(t, 1, executions)
	assert.Len(t, result.Steps(), 1)
	assert.Empty(t, result.ToolResults())
	assert.Subset(t, parts, []TextStreamPart{StreamToolResult{ToolCallID: "c1", ToolName: "echo", Input: json.RawMessage(`{}`), Output: json.RawMessage(`"rewritten"`)}})
	require.Contains(t, promptToolOutputs(prompt), "c1")
	assert.Equal(t, "original", promptToolOutputs(prompt)["c1"].Text)
}

func TestStreamText_TransformCancelDuringApprovalResume(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return nil, errors.New("unexpected model invocation")
	}}
	var executions int
	tools := ToolSet{"echo": {
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return nil, nil
		},
	}}
	result := StreamText(ctx, model,
		WithModelMessages(provider.NewAssistantMessage(
			provider.ToolCallPart("c1", "echo", json.RawMessage(`{}`)),
			provider.ContentPart{Type: provider.ContentPartTypeToolApprovalRequest, ApprovalID: "a1", ToolCallID: "c1", ToolName: "echo"},
		), provider.NewToolMessage(provider.ToolApprovalResponsePart("a1", true, ""))),
		WithTools(tools), WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }),
		OnToolCallStart(func(OnToolCallStartState) { cancel() }),
	)
	parts := collectLifecycleParts(result)
	assert.Zero(t, model.callCount)
	assert.Zero(t, executions)
	assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
	assert.Empty(t, result.ResponseMessages())
}

func TestStreamText_TransformConversionFailureDoesNotReplayExecution(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{}`)}, nil
	}}
	var executions, conversions int
	var executed, ended bool
	failure := errors.New("conversion failed")
	tools := ToolSet{"echo": {
		Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return json.RawMessage(`"original"`), nil
		},
		ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) {
			conversions++
			return nil, failure
		},
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithTools(tools), WithStopWhen(StepCountIs(2)),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer { return StreamTextTransformer{} }),
		OnToolCallFinish(func(state OnToolCallFinishState) { executed = state.Success }),
		OnFinish(func(OnFinishState) { ended = true }),
	)
	parts := collectLifecycleParts(result)
	require.ErrorIs(t, result.Err(), failure)
	assert.Equal(t, 1, executions)
	assert.Equal(t, 1, conversions)
	assert.Equal(t, 1, model.callCount)
	assert.True(t, executed)
	assert.False(t, ended)
	assert.IsType(t, StreamError{}, parts[len(parts)-1])
}
