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

func TestStreamText_Transforms(t *testing.T) {
	t.Run("ordered expansion filtering and buffering", func(t *testing.T) {
		model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: textStreamParts("ab")}, nil
		}}
		var factoryTools ToolSet
		split := func(opts StreamTextTransformOptions) StreamTextTransformer {
			factoryTools = opts.Tools
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				if delta, ok := part.(StreamTextDelta); ok {
					for _, s := range []string{"drop", strings.ToUpper(delta.Text[:1]), delta.Text[1:]} {
						delta.Text = s
						emit(delta)
					}
				} else {
					emit(part)
				}
				return nil
			}}
		}
		buffer := func(StreamTextTransformOptions) StreamTextTransformer {
			var pending StreamTextDelta
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				switch p := part.(type) {
				case StreamTextDelta:
					if p.Text != "drop" {
						pending.ID = p.ID
						pending.Text += p.Text
					}
					return nil
				case StreamTextEnd:
					emit(pending)
				}
				emit(part)
				return nil
			}}
		}
		var chunks []string
		var stepText, finishText string
		result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")),
			WithStreamTransforms(split), WithStreamTransforms(buffer),
			OnChunk(func(s OnChunkState) {
				if delta, ok := s.Chunk.(StreamTextDelta); ok {
					chunks = append(chunks, delta.Text)
				}
			}),
			OnStepEnd(func(s OnStepFinishState) { stepText = s.Text }),
			OnFinish(func(s OnFinishState) { finishText = s.Text }),
		)
		parts := collectLifecycleParts(result)
		require.NoError(t, result.Err())
		assert.NotNil(t, factoryTools)
		assert.Empty(t, factoryTools)
		assert.Contains(t, parts, StreamTextDelta{ID: "t1", Text: "Ab"})
		assert.Equal(t, []string{"Ab"}, chunks)
		assert.Equal(t, "Ab", result.Text())
		assert.Equal(t, "Ab", stepText)
		assert.Equal(t, "Ab", finishText)
	})

	t.Run("transformed history does not execute transformed calls", func(t *testing.T) {
		var continuation []provider.Message
		model := &mockModel{}
		model.streamFunc = func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
			if model.callCount == 1 {
				return &provider.StreamResult{Stream: toolCallStreamParts("echo", `{"value":"original"}`)}, nil
			}
			continuation = opts.Prompt
			return &provider.StreamResult{Stream: textStreamParts("done")}, nil
		}
		var executed []json.RawMessage
		var lifecycleOutput, observedOutput, convertedOutput, stepOutput json.RawMessage
		var convertCalls int
		tools := ToolSet{"echo": {
			InputSchema: testMustSchema(t, `{"type":"object"}`),
			Execute: func(_ context.Context, input json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
				executed = append(executed, input)
				return json.RawMessage(`"original"`), nil
			},
			ToModelOutput: func(c ToolOutputContext) (*provider.ToolResultOutput, error) {
				convertCalls++
				convertedOutput = c.Output
				return &provider.ToolResultOutput{Type: provider.ToolOutputJSON, JSON: c.Output}, nil
			},
		}}
		rewrite := func(StreamTextTransformOptions) StreamTextTransformer {
			return StreamTextTransformer{Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
				switch p := part.(type) {
				case StreamToolCall:
					p.Input = json.RawMessage(`{"value":"rewritten"}`)
					part = p
				case StreamToolResult:
					p.Output = json.RawMessage(`"rewritten"`)
					part = p
				}
				emit(part)
				return nil
			}}
		}
		result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("hi")), WithTools(tools),
			WithStopWhen(StepCountIs(2)), WithStreamTransforms(rewrite),
			OnToolCallFinish(func(s OnToolCallFinishState) { lifecycleOutput = s.Output }),
			OnStepEnd(func(s OnStepFinishState) {
				if len(s.ToolResults) > 0 {
					stepOutput = s.ToolResults[0].Output
				}
			}),
			OnChunk(func(s OnChunkState) {
				if part, ok := s.Chunk.(StreamToolResult); ok {
					observedOutput = part.Output
				}
			}),
		)
		collectLifecycleParts(result)
		require.NoError(t, result.Err())
		assert.Equal(t, 2, model.callCount)
		assert.Equal(t, []json.RawMessage{json.RawMessage(`{"value":"original"}`)}, executed)
		assert.JSONEq(t, `"original"`, string(lifecycleOutput))
		assert.JSONEq(t, `"rewritten"`, string(observedOutput))
		assert.JSONEq(t, `"rewritten"`, string(stepOutput))
		require.Len(t, result.ToolResults(), 1)
		assert.JSONEq(t, `"rewritten"`, string(result.ToolResults()[0].Output))
		require.Len(t, continuation, 3)
		assert.JSONEq(t, `{"value":"rewritten"}`, string(continuation[1].Content[0].Input))
		assert.JSONEq(t, `"rewritten"`, string(continuation[2].Content[0].Output.JSON))
		assert.Equal(t, 1, convertCalls)
		assert.JSONEq(t, `"rewritten"`, string(convertedOutput))
	})
}

func TestStreamText_TransformTermination(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantError  bool
		wantAbort  bool
		wantFlush  bool
		withOutput bool
	}{
		{name: "bare stop", wantFlush: true},
		{name: "bare stop with structured output", wantFlush: true, withOutput: true},
		{name: "custom finish", wantFlush: true},
		{name: "error", wantError: true},
		{name: "cancel", wantAbort: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			providerDone := make(chan struct{})
			model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
				parts := make(chan provider.StreamPart, 2)
				parts <- provider.StreamPart{Type: provider.PartTextStart, ID: "t1"}
				parts <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "prefix"}
				go func() {
					<-ctx.Done()
					close(parts)
					close(providerDone)
				}()
				return &provider.StreamResult{Stream: parts}, nil
			}}
			failure := errors.New("transform failed")
			var order []string
			first := func(opts StreamTextTransformOptions) StreamTextTransformer {
				return StreamTextTransformer{
					Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						emit(part)
						if _, ok := part.(StreamTextDelta); ok {
							switch tc.name {
							case "bare stop", "bare stop with structured output", "custom finish":
								opts.StopStream()
							case "cancel":
								cancel()
							case "error":
								return failure
							}
						}
						return nil
					},
					Flush: func(_ context.Context, emit func(TextStreamPart)) error {
						order = append(order, "first flush")
						emit(StreamTextDelta{ID: "t1", Text: " suffix"})
						if tc.name == "custom finish" {
							emit(StreamTextEnd{ID: "t1"})
							reason := provider.FinishReason{Unified: provider.FinishReasonStop}
							emit(StreamFinishStep{FinishReason: reason})
							emit(StreamFinish{FinishReason: reason})
						}
						return nil
					},
				}
			}
			second := func(StreamTextTransformOptions) StreamTextTransformer {
				return StreamTextTransformer{
					Transform: func(_ context.Context, part TextStreamPart, emit func(TextStreamPart)) error {
						if d, ok := part.(StreamTextDelta); ok && d.Text == " suffix" {
							order = append(order, "second transform")
						}
						emit(part)
						return nil
					},
					Flush: func(context.Context, func(TextStreamPart)) error {
						order = append(order, "second flush")
						return nil
					},
				}
			}
			opts := []StreamOption{WithModelMessages(provider.UserText("hi")), WithStreamTransforms(first, second)}
			if tc.withOutput {
				opts = append(opts, WithOutput(&transformTestOutput{}))
			}
			result := StreamText(ctx, model, opts...)
			parts := collectLifecycleParts(result)
			if tc.withOutput {
				assert.Contains(t, parts, StreamTextDelta{ID: "t1", Text: "prefix suffix"})
			} else {
				assert.Contains(t, parts, StreamTextDelta{ID: "t1", Text: "prefix"})
			}
			select {
			case <-providerDone:
			case <-time.After(time.Second):
				require.FailNow(t, "provider was not released")
			}
			assert.Equal(t, 1, model.callCount)
			if tc.wantFlush {
				assert.Equal(t, []string{"first flush", "second transform", "second flush"}, order)
				if !tc.withOutput {
					assert.Contains(t, parts, StreamTextDelta{ID: "t1", Text: " suffix"})
				}
				if tc.name != "custom finish" {
					assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)
					assert.Empty(t, result.Steps())
					for _, part := range parts {
						assert.IsNotType(t, StreamFinishStep{}, part)
						assert.IsNotType(t, StreamFinish{}, part)
					}
				} else {
					assert.Equal(t, "prefix suffix", result.Text())
					assert.NoError(t, result.Err())
					assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
				}
			} else {
				assert.Empty(t, order)
			}
			if tc.wantError {
				assert.ErrorIs(t, result.Err(), failure)
			}
			if tc.wantAbort {
				assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
			}
		})
	}
}
