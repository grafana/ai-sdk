package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_TransformStructuredOutput(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("not JSON")}, nil
	}}
	out := &transformTestOutput{}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithOutput(out),
		WithStreamTransforms(transformText(func(string) string { return `{"value":42}` })),
	)
	collectLifecycleParts(result)
	require.NoError(t, result.Err())
	require.NoError(t, result.OutputError())
	assert.Equal(t, map[string]int{"value": 42}, result.OutputValue())
	assert.Equal(t, []string{`{"value":42}`}, out.partialInputs)
	partial := <-result.PartialOutputStream()
	assert.JSONEq(t, `{"value":42}`, string(partial))
}

func TestStreamText_TransformAgentOnly(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("base")}, nil
	}}
	addPeriod := transformText(func(s string) string { return s + "." })
	agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithStreamTransforms(addPeriod)))
	result := agent.Stream(t.Context(), WithAgentPrompt("hi"), WithAgentStreamOptions(WithStreamTransforms(transformText(strings.ToUpper))))
	collectLifecycleParts(result)
	require.NoError(t, result.Err())
	assert.Equal(t, "BASE.", result.Text())
	unary, err := agent.Generate(t.Context(), WithAgentPrompt("hi"))
	require.NoError(t, err)
	assert.Equal(t, "base", unary.Text)
}

func TestStreamText_TransformStopBeforeDispatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan struct{})
	model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		parts := make(chan provider.StreamPart)
		go func() {
			defer close(done)
			defer close(parts)
			select {
			case parts <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "id", ToolName: "echo", Input: `{}`}:
			case <-ctx.Done():
				return
			}
			select {
			case parts <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}:
			case <-ctx.Done():
			}
		}()
		return &provider.StreamResult{Stream: parts}, nil
	}}
	var execCalls int
	tools := ToolSet{"echo": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		execCalls++
		return json.RawMessage(`"no"`), nil
	}}}
	transform := func(opts StreamTextTransformOptions) StreamTextTransformer {
		return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
			switch part.(type) {
			case StreamToolCall:
				opts.StopStream()
			default:
				emit(part)
			}
			return nil
		}}
	}
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("hi")), WithTools(tools), WithStopWhen(StepCountIs(3)), WithStreamTransforms(transform))
	parts := collectLifecycleParts(result)
	require.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
	assert.IsType(t, StreamStartStep{}, parts[len(parts)-1])
	assert.Equal(t, 1, model.callCount)
	assert.Zero(t, execCalls)
	select {
	case <-done:
	case <-ctx.Done():
		require.FailNow(t, "provider did not exit after transform stop")
	}
}

func TestStreamText_TransformFlushFailure(t *testing.T) {
	failure := errors.New("flush failed")
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	var ended bool
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
		OnFinish(func(OnFinishState) { ended = true }),
		WithStreamTransforms(func(StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Flush: func(context.Context, func(TextStreamPart)) error { return failure }}
		}),
	)
	parts := collectLifecycleParts(result)
	require.ErrorIs(t, result.Err(), failure)
	assert.False(t, ended)
	assert.IsType(t, StreamError{}, parts[len(parts)-1])
	for _, part := range parts {
		assert.IsNotType(t, StreamFinish{}, part)
	}
	assert.Equal(t, "done", result.Text())
}

func transformText(rewrite func(string) string) StreamTextTransform {
	return func(StreamTextTransformOptions) StreamTextTransformer {
		return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
			if delta, ok := part.(StreamTextDelta); ok {
				delta.Text = rewrite(delta.Text)
				part = delta
			}
			emit(part)
			return nil
		}}
	}
}

type transformTestOutput struct {
	partialInputs []string
}

func (*transformTestOutput) ResponseFormat() *provider.ResponseFormat {
	return &provider.ResponseFormat{Type: provider.ResponseFormatJSON}
}

func (*transformTestOutput) ParseComplete(text string) (any, error) {
	var value map[string]int
	err := json.Unmarshal([]byte(text), &value)
	return value, err
}

func (o *transformTestOutput) ParsePartial(text string) (any, bool) {
	o.partialInputs = append(o.partialInputs, text)
	value, err := o.ParseComplete(text)
	return value, err == nil
}
