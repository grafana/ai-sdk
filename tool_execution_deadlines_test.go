package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_ModelTimersStopAtResponseEnd(t *testing.T) {
	const budget = time.Second
	for _, tc := range []struct {
		name  string
		parts []provider.StreamPart
		check func(*testing.T, *StreamTextResult, []TextStreamPart)
	}{
		{
			name: "finish before trailing parts and closure",
			parts: []provider.StreamPart{
				{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
				{Type: provider.PartRaw, RawValue: json.RawMessage(`"trailing raw event"`)},
			},
			check: func(t *testing.T, result *StreamTextResult, parts []TextStreamPart) {
				require.NoError(t, result.Err())
				assert.Contains(t, parts, StreamRaw{RawValue: json.RawMessage(`"trailing raw event"`)})
				assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
			},
		},
		{
			name: "provider error before callbacks",
			parts: []provider.StreamPart{
				{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "model failed"})},
			},
			check: func(t *testing.T, result *StreamTextResult, _ []TextStreamPart) {
				require.ErrorContains(t, result.Err(), "model failed")
			},
		},
		{
			name:  "closure before buffered output flush",
			parts: []provider.StreamPart{{Type: provider.PartTextDelta, ID: "text", Delta: `{}`}},
			check: func(t *testing.T, result *StreamTextResult, parts []TextStreamPart) {
				require.NoError(t, result.Err())
				assert.Contains(t, parts, StreamTextDelta{ID: "text", Text: `{}`})
				assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				result := StreamText(context.Background(), effectiveToolChoiceModel(tc.parts),
					WithModelMessages(provider.UserText("test")), WithOutput(testJSONOutput{}),
					WithTimeout(TimeoutConfig{FirstChunk: budget, Chunk: budget}),
					OnError(func(error) { time.Sleep(2 * budget) }),
					OnChunk(func(state OnChunkState) {
						switch state.Chunk.(type) {
						case StreamRaw, StreamTextDelta:
							time.Sleep(2 * budget)
						}
					}),
				)
				parts := collectLifecycleParts(result)
				require.NotEmpty(t, parts)
				assert.NoError(t, result.abortError())
				tc.check(t, result, parts)
			})
		})
	}
}

func TestStreamText_ModelChunkTimerRearmsAfterBoundary(t *testing.T) {
	for _, tc := range []struct {
		name string
		part provider.StreamPart
	}{
		{"finish", provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}},
		{"recoverable error", provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "provider warning"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				stream := make(chan provider.StreamPart, 2)
				stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "initial", Delta: "first output"}
				stream <- tc.part
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: stream}, nil
				}}
				const firstBudget, chunkBudget = time.Second, 3 * time.Second
				result := StreamText(ctx, model, WithModelMessages(provider.UserText("test")), WithTimeout(TimeoutConfig{FirstChunk: firstBudget, Chunk: chunkBudget}))
				synctest.Wait()
				time.Sleep(chunkBudget + time.Millisecond)
				synctest.Wait()
				select {
				case <-result.done:
					require.FailNow(t, "model output timer ran between the boundary and resumed output", "abort: %v", result.abortError())
				default:
				}

				stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "resumed", Delta: "new output"}
				synctest.Wait()
				time.Sleep(firstBudget + time.Millisecond)
				synctest.Wait()
				select {
				case <-result.done:
					require.FailNow(t, "resumed output must not rearm the first-output timer", "abort: %v", result.abortError())
				default:
				}

				time.Sleep(chunkBudget - firstBudget)
				synctest.Wait()
				select {
				case <-result.done:
					assert.ErrorIs(t, result.abortError(), context.Canceled)
				default:
					assert.Fail(t, "resumed output did not arm the chunk timer")
				}
			})
		})
	}
}

func TestModelOutputTimer_DelayedExpiration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		watchdog := modelOutputTimer{cancel: cancel}
		defer watchdog.stop()
		watchdog.reset(time.Second)
		dispatched := watchdog.expire
		watchdog.stop()
		time.Sleep(time.Second)
		dispatched()
		assert.NoError(t, ctx.Err())

		watchdog.reset(2 * time.Second)
		dispatched()
		assert.NoError(t, ctx.Err())
		<-ctx.Done()
		assert.ErrorIs(t, ctx.Err(), context.Canceled)
	})
}

func TestModelOutputTimer_LateOutputCannotClearExpiredDeadline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		nextBudget time.Duration
	}{
		{name: "clear first-output timer"},
		{name: "rearm inter-output timer", nextBudget: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				watchdog := modelOutputTimer{cancel: cancel}
				defer watchdog.stop()
				watchdog.reset(time.Second)
				require.True(t, watchdog.timer.Stop())
				time.Sleep(time.Second)

				watchdog.reset(tc.nextBudget)
				assert.ErrorIs(t, ctx.Err(), context.Canceled)
			})
		})
	}
}

func TestStreamText_ToolDeadlinesAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := effectiveToolChoiceModel([]provider.StreamPart{
			{Type: provider.PartToolCall, ToolCallID: "short", ToolName: "short", Input: `{}`},
			{Type: provider.PartToolCall, ToolCallID: "lookup", ToolName: "lookup", Input: `{}`},
			{Type: provider.PartToolCall, ToolCallID: "long", ToolName: "long", Input: `{}`},
			{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
		})
		start := time.Now()
		started := make(chan string, 3)
		execute := func(ctx context.Context, _ json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
			started <- opts.ToolCallID
			return nil, waitForToolCancellation(ctx)
		}
		result := StreamText(context.Background(), model,
			WithModelMessages(provider.UserText("test")),
			WithTimeout(TimeoutConfig{Tool: 3 * time.Second, Chunk: 100 * time.Millisecond, Tools: map[string]time.Duration{
				"short": time.Second, "Lookup": 2 * time.Second, "long": 5 * time.Second,
			}}),
			WithTools(ToolSet{"short": {Execute: execute}, "lookup": {Execute: execute}, "long": {Execute: execute}}),
		)
		synctest.Wait()
		require.Len(t, started, 3)
		var elapsed []time.Duration
		var failures []string
		for part := range result.FullStream() {
			if failure, ok := part.(StreamToolError); ok {
				assert.ErrorIs(t, failure.Error, context.DeadlineExceeded)
				elapsed = append(elapsed, time.Since(start))
				failures = append(failures, failure.ToolCallID)
			}
		}
		assert.Equal(t, []string{"short", "lookup", "long"}, failures)
		assert.Equal(t, []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}, elapsed)
		assert.NoError(t, result.Err())
		assert.NoError(t, result.abortError())
	})
}

func TestStreamText_ToolDeadlineStartsAfterAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		resume bool
	}{
		{name: "fresh"},
		{name: "approved in history", resume: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const budget = time.Second
				model, messages, _ := toolConcurrencyModel(tc.resume, "a", "b")
				var modelResults []provider.ContentPart
				stream := model.streamFunc
				model.streamFunc = func(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
					modelResults = nil
					for _, msg := range opts.Prompt {
						for _, part := range msg.Content {
							if part.Type == provider.ContentPartTypeToolResult {
								modelResults = append(modelResults, part)
							}
						}
					}
					return stream(ctx, opts)
				}
				var callbacks []string
				var deadlines []time.Duration
				start := time.Now()
				result := StreamText(context.Background(), model,
					WithModelMessages(messages...), WithStopWhen(StepCountIs(2)), WithToolCallConcurrency(1),
					WithTimeout(TimeoutConfig{Tool: budget}),
					OnToolCallStart(func(state OnToolCallStartState) {
						callbacks = append(callbacks, "start:"+state.ToolCall.ToolCallID)
						time.Sleep(2 * budget)
					}),
					OnToolCallFinish(func(state OnToolCallFinishState) {
						callbacks = append(callbacks, "finish:"+state.ToolCall.ToolCallID)
						assert.False(t, state.Success)
						assert.ErrorIs(t, state.Error, context.DeadlineExceeded)
						assert.Equal(t, budget.Milliseconds(), state.DurationMs)
					}),
					WithTools(ToolSet{"tool": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, opts ToolExecutionOptions, yield func(json.RawMessage) error) error {
						callbacks = append(callbacks, "execute:"+opts.ToolCallID)
						deadline, ok := ctx.Deadline()
						assert.True(t, ok)
						assert.Equal(t, budget, time.Until(deadline))
						deadlines = append(deadlines, deadline.Sub(start))
						if err := yield(json.RawMessage(`"partial"`)); err != nil {
							return err
						}
						return waitForToolCancellation(ctx)
					}}}),
				)
				var events []string
				for part := range result.FullStream() {
					switch part := part.(type) {
					case StreamToolResult:
						assert.True(t, part.Preliminary)
						assert.JSONEq(t, `"partial"`, string(part.Output))
						events = append(events, "preliminary:"+part.ToolCallID)
					case StreamToolError:
						assert.ErrorIs(t, part.Error, context.DeadlineExceeded)
						events = append(events, "error:"+part.ToolCallID)
					}
				}
				assert.Equal(t, []time.Duration{3 * budget, 6 * budget}, deadlines)
				assert.Equal(t, []string{"start:a", "execute:a", "finish:a", "start:b", "execute:b", "finish:b"}, callbacks)
				assert.Equal(t, []string{"preliminary:a", "error:a", "preliminary:b", "error:b"}, events)
				assert.Equal(t, "done", result.Text())
				assert.NoError(t, result.Err())
				assert.NoError(t, result.abortError())
				require.Len(t, modelResults, 2)
				for i, id := range []string{"a", "b"} {
					part := modelResults[i]
					assert.Equal(t, id, part.ToolCallID)
					require.NotNil(t, part.Output)
					assert.Equal(t, provider.ToolOutputErrorText, part.Output.Type)
					assert.Equal(t, context.DeadlineExceeded.Error(), part.Output.Text)
				}
			})
		})
	}
}

func TestStreamText_ToolDeadlineUnblocksPreliminaryOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const budget = time.Second
		model, messages, _ := toolConcurrencyModel(false, "a")
		unblocked := make(chan error, 1)
		result := StreamText(context.Background(), model, WithModelMessages(messages...),
			WithTimeout(TimeoutConfig{Tool: budget}),
			OnChunk(func(state OnChunkState) {
				if part, ok := state.Chunk.(StreamToolResult); ok && string(part.Output) == `1` {
					select {
					case err := <-unblocked:
						assert.ErrorIs(t, err, context.DeadlineExceeded)
					case <-time.After(2 * budget):
						assert.Fail(t, "tool deadline did not release the blocked preliminary output")
					}
				}
			}),
			WithTools(ToolSet{"tool": {ExecuteStream: func(_ context.Context, _ json.RawMessage, _ ToolExecutionOptions, yield func(json.RawMessage) error) error {
				for _, value := range []string{"1", "2", "3"} {
					if err := yield(json.RawMessage(value)); err != nil {
						unblocked <- err
						return err
					}
				}
				return nil
			}}}),
		)
		var outputs []string
		for part := range result.FullStream() {
			switch part := part.(type) {
			case StreamToolResult:
				assert.True(t, part.Preliminary)
				outputs = append(outputs, string(part.Output))
			case StreamToolError:
				assert.ErrorIs(t, part.Error, context.DeadlineExceeded)
				outputs = append(outputs, "error")
			}
		}
		assert.Equal(t, []string{"1", "2", "error"}, outputs)
		assert.NoError(t, result.abortError())
	})
}

func TestStreamText_ParentCancellationOverridesToolDeadline(t *testing.T) {
	const parentBudget = time.Second
	callerStopped := errors.New("caller stopped")
	for _, tc := range []struct {
		name    string
		timeout TimeoutConfig
		cause   error
	}{
		{"caller", TimeoutConfig{Tool: 5 * parentBudget}, callerStopped},
		{"total", TimeoutConfig{Tool: 5 * parentBudget, Total: parentBudget}, context.DeadlineExceeded},
		{"step", TimeoutConfig{Tool: 5 * parentBudget, Step: parentBudget}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				model, messages, _ := toolConcurrencyModel(false, "a")
				result := StreamText(ctx, model, WithModelMessages(messages...), WithTimeout(tc.timeout),
					WithTools(ToolSet{"tool": {Execute: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
						if tc.cause == callerStopped {
							timer := time.AfterFunc(parentBudget, func() { cancel(callerStopped) })
							defer timer.Stop()
						}
						start := time.Now()
						err := waitForToolCancellation(ctx)
						assert.Equal(t, parentBudget, time.Since(start))
						assert.ErrorIs(t, context.Cause(ctx), tc.cause)
						return nil, err
					}}}),
				)
				parts := collectLifecycleParts(result)
				require.NotEmpty(t, parts)
				assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
				assert.ErrorIs(t, result.abortError(), tc.cause)
			})
		})
	}
}

func TestGenerateText_ToolDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model, messages, _ := toolConcurrencyModel(false, "a")
		result, err := GenerateText(context.Background(), model, WithModelMessages(messages...),
			WithTimeout(TimeoutConfig{Tool: time.Hour, Tools: map[string]time.Duration{"tool": 0}}),
			WithStopWhen(StepCountIs(2)), WithTools(ToolSet{"tool": {Execute: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
				assert.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
				return nil, ctx.Err()
			}}}),
		)
		require.NoError(t, err)
		assert.Equal(t, "done", result.Text)
		require.Len(t, result.Steps, 2)
		assert.Contains(t, result.Steps[0].Content, ToolErrorContent{ToolCallID: "a", ToolName: "tool", Input: json.RawMessage(`{}`), Error: context.DeadlineExceeded})
	})
}

func TestToolLoopAgent_GenerateUsesToolDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model, messages, _ := toolConcurrencyModel(false, "a")
		agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithStopWhen(StepCountIs(2)),
			WithTimeout(TimeoutConfig{Tools: map[string]time.Duration{"tool": time.Second}}),
			WithTools(ToolSet{"tool": {Execute: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
				return nil, waitForToolCancellation(ctx)
			}}}),
		))
		result, err := agent.Generate(context.Background(), WithAgentModelMessages(messages...))
		require.NoError(t, err)
		assert.Equal(t, "done", result.Text)
		require.Len(t, result.Steps, 2)
		assert.Contains(t, result.Steps[0].Content, ToolErrorContent{ToolCallID: "a", ToolName: "tool", Input: json.RawMessage(`{}`), Error: context.DeadlineExceeded})
	})
}

func TestToolLoopAgent_ToolDeadlineSettingsAreIsolated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const budget = time.Second
		tool := Tool{Execute: func(ctx context.Context, _ json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
			deadline, ok := ctx.Deadline()
			want := opts.Context.(time.Duration)
			assert.Equal(t, want != 0, ok)
			if ok {
				assert.Equal(t, want, time.Until(deadline))
			}
			time.Sleep(10 * time.Millisecond)
			return json.RawMessage(`true`), ctx.Err()
		}}
		overrides := map[string]time.Duration{"tool": budget}
		timeout := WithTimeout(TimeoutConfig{Tools: overrides})
		delete(overrides, "tool")
		agent := NewToolLoopAgent(&statelessToolConcurrencyModel{}, WithToolLoopAgentOptions(timeout,
			WithStopWhen(StepCountIs(1)), WithTools(ToolSet{"tool": tool})))
		withDeadline := agent.Stream(context.Background(), WithAgentPrompt("test"), WithAgentRuntimeContext(budget))
		withoutDeadline, err := agent.Generate(context.Background(), WithAgentPrompt("test"),
			WithAgentRuntimeContext(time.Duration(0)), WithAgentOptions(WithTimeout(TimeoutConfig{Tools: map[string]time.Duration{"other": budget}})),
		)
		withDeadline.Wait()
		require.NoError(t, err)
		assert.NoError(t, withDeadline.Err())
		assert.Len(t, withDeadline.ToolResults(), 2)
		assert.Len(t, withoutDeadline.ToolResults, 2)
	})
}

func waitForToolCancellation(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("test tool context did not cancel")
	}
}

func TestStreamText_ModelChunkTimerDoesNotLimitLocalTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model, messages, _ := toolConcurrencyModel(false, "a")
		result := StreamText(context.Background(), model,
			WithModelMessages(messages...), WithTimeout(TimeoutConfig{FirstChunk: time.Second, Chunk: time.Second}),
			WithTools(ToolSet{"tool": {ExecuteStream: func(ctx context.Context, _ json.RawMessage, _ ToolExecutionOptions, yield func(json.RawMessage) error) error {
				select {
				case <-time.After(2 * time.Second):
					return yield(json.RawMessage(`"done"`))
				case <-ctx.Done():
					return ctx.Err()
				}
			}}}),
		)
		parts := collectLifecycleParts(result)
		assert.NoError(t, result.abortError())
		require.NotEmpty(t, parts)
		assert.IsType(t, StreamFinish{}, parts[len(parts)-1])
		require.Len(t, result.ToolResults(), 1)
		assert.JSONEq(t, `"done"`, string(result.ToolResults()[0].Output))
	})
}
