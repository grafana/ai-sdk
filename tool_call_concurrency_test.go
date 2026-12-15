package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolCallConcurrency_Batch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		resume  bool
		options []StreamOption
		initial []string
	}{
		{"fresh_bounded", false, []StreamOption{WithToolCallConcurrency(2)}, []string{"a", "b"}},
		{"resumed_bounded", true, []StreamOption{WithToolCallConcurrency(2)}, []string{"a", "b"}},
		{"default_unbounded", false, nil, []string{"a", "b", "c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				gates := newToolExecutionGates("a", "b", "c")
				model, messages, promptOrder := toolConcurrencyModel(tc.resume, "a", "b", "c")
				var emitted []string
				opts := []StreamOption{
					WithTools(ToolSet{"tool": Tool{Execute: gates.execute}}),
					WithModelMessages(messages...),
					WithStopWhen(StepCountIs(2)),
					OnChunk(func(state OnChunkState) {
						if result, ok := state.Chunk.(StreamToolResult); ok && !result.Preliminary {
							emitted = append(emitted, result.ToolCallID)
						}
					}),
				}
				result := StreamText(ctx, model, append(opts, tc.options...)...)
				synctest.Wait()
				require.ElementsMatch(t, tc.initial, gates.takeStarted())
				require.Empty(t, emitted)

				close(gates.releases["b"])
				synctest.Wait()
				if len(tc.initial) == 2 {
					require.Equal(t, []string{"c"}, gates.takeStarted())
				}
				require.Equal(t, []string{"b"}, emitted)
				close(gates.releases["c"])
				synctest.Wait()
				require.Equal(t, []string{"b", "c"}, emitted)
				close(gates.releases["a"])

				result.Wait()
				require.NoError(t, result.Err())
				assert.Equal(t, []string{"b", "c", "a"}, emitted)
				assert.Equal(t, []string{"a", "b", "c"}, *promptOrder)
			})
		})
	}
}

func TestToolCallConcurrency_SequentialApprovals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		generate func(context.Context, *mockModel, []provider.Message, ToolSet) (*GenerateTextResult, error)
	}{
		{"generate", func(ctx context.Context, model *mockModel, messages []provider.Message, tools ToolSet) (*GenerateTextResult, error) {
			return GenerateText(ctx, model, WithModelMessages(messages...), WithTools(tools), WithToolCallConcurrency(1))
		}},
		{"agent_override", func(ctx context.Context, model *mockModel, messages []provider.Message, tools ToolSet) (*GenerateTextResult, error) {
			agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithTools(tools), WithToolCallConcurrency(2)))
			return agent.Generate(ctx, WithAgentModelMessages(messages...), WithAgentOptions(WithToolCallConcurrency(1)))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				gates := newToolExecutionGates("a", "b")
				model, messages, promptOrder := toolConcurrencyModel(true, "a", "b")
				var result *GenerateTextResult
				var err error
				done := make(chan struct{})
				go func() {
					defer close(done)
					result, err = tc.generate(ctx, model, messages, ToolSet{"tool": Tool{Execute: gates.execute, NeedsApproval: ApprovalRequired()}})
				}()
				synctest.Wait()
				require.Equal(t, []string{"a"}, gates.takeStarted())
				require.Zero(t, model.callCount)
				close(gates.releases["a"])
				synctest.Wait()
				require.Equal(t, []string{"b"}, gates.takeStarted())
				require.Zero(t, model.callCount)
				close(gates.releases["b"])
				<-done
				require.NoError(t, err)
				assert.Equal(t, "done", result.Text)
				assert.Equal(t, []string{"a", "b"}, *promptOrder)
			})
		})
	}
}

func TestToolCallConcurrency_ApprovalPolicyKeepsResponseOrder(t *testing.T) {
	model, messages, promptOrder := toolConcurrencyModel(true, "a", "b", "c", "d")
	var policies, executed, denied []string
	result := StreamText(t.Context(), model, WithModelMessages(messages...), WithToolCallConcurrency(1),
		WithToolApproval(ToolApprovalFunc(func(opts ToolApprovalOptions) (ToolApprovalDecision, error) {
			policies = append(policies, opts.ToolCall.ToolCallID)
			if len(policies) <= 2 {
				return ToolApprovalDecision{Status: ToolApprovalApproved}, nil
			}
			return ToolApprovalDecision{Status: ToolApprovalDenied}, nil
		})),
		WithTools(ToolSet{"tool": Tool{Execute: func(_ context.Context, _ json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
			executed = append(executed, opts.ToolCallID)
			return json.RawMessage(`{}`), nil
		}}}),
	)
	for part := range result.FullStream() {
		if event, ok := part.(StreamToolOutputDenied); ok {
			denied = append(denied, event.ToolCallID)
		}
	}
	require.NoError(t, result.Err())
	assert.Equal(t, []string{"d", "c", "b", "a"}, policies)
	assert.Equal(t, []string{"c", "d"}, executed)
	assert.Equal(t, []string{"b", "a"}, denied)
	assert.Equal(t, []string{"c", "d", "b", "a"}, *promptOrder)
}

func TestToolCallConcurrency_UnavailableApprovedExecutor(t *testing.T) {
	model, messages, _ := toolConcurrencyModel(true, "a", "b")
	messages[1].Content[0].ToolName = "first"
	messages[1].Content[2].ToolName = "second"

	result := StreamText(t.Context(), model, WithModelMessages(messages...), WithToolCallConcurrency(1))
	result.Wait()
	var notExecutable *ToolNotExecutableError
	require.ErrorAs(t, result.Err(), &notExecutable)
	assert.Equal(t, "second", notExecutable.ToolName)
	assert.Zero(t, model.callCount)
}

func TestToolCallConcurrency_Cancellation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resume    bool
		modelRuns int
	}{{"fresh", false, 1}, {"resumed", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				gates := newToolExecutionGates("a", "b", "c")
				model, messages, _ := toolConcurrencyModel(tc.resume, "a", "b", "c")
				starts := make(chan string, 3)
				finishes := make(chan OnToolCallFinishState, 3)
				result := StreamText(ctx, model, WithTools(ToolSet{"tool": Tool{Execute: gates.execute}}),
					WithModelMessages(messages...), WithToolCallConcurrency(1), WithStopWhen(StepCountIs(2)),
					OnToolCallStart(func(state OnToolCallStartState) { starts <- state.ToolCall.ToolCallID }),
					OnToolCallFinish(func(state OnToolCallFinishState) { finishes <- state }),
				)
				synctest.Wait()
				require.Equal(t, []string{"a"}, gates.takeStarted())
				close(gates.releases["a"])
				synctest.Wait()
				require.Equal(t, []string{"b"}, gates.takeStarted())
				cancel()
				var aborted bool
				var terminalIDs []string
				for part := range result.FullStream() {
					switch event := part.(type) {
					case StreamAbort:
						aborted = true
					case StreamToolError:
						terminalIDs = append(terminalIDs, event.ToolCallID)
					case StreamToolResult:
						terminalIDs = append(terminalIDs, event.ToolCallID)
					}
				}
				result.Wait()
				require.Len(t, starts, 2)
				assert.Equal(t, "a", <-starts)
				assert.Equal(t, "b", <-starts)
				require.Len(t, finishes, 2)
				assert.True(t, (<-finishes).Success)
				assert.ErrorIs(t, (<-finishes).Error, context.Canceled)
				assert.Empty(t, gates.takeStarted())
				assert.True(t, aborted)
				assert.ErrorIs(t, result.abortError(), context.Canceled)
				assert.NoError(t, result.Err())
				assert.Equal(t, []string{"a", "b"}, terminalIDs)
				assert.Equal(t, tc.modelRuns, model.callCount)
				var retained []string
				for _, message := range result.ResponseMessages() {
					for _, part := range message.Content {
						if part.Type == provider.ContentPartTypeToolResult {
							retained = append(retained, part.ToolCallID)
						}
					}
				}
				assert.Equal(t, []string{"a", "b"}, retained)
			})
		})
	}
}

func TestToolCallConcurrency_StreamingToolHoldsSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		model, messages, promptOrder := toolConcurrencyModel(false, "a", "b")
		gates := newToolExecutionGates("a", "b")
		failure := errors.New("tool failed after preliminary output")
		tool := Tool{ExecuteStream: func(ctx context.Context, input json.RawMessage, opts ToolExecutionOptions, emit func(json.RawMessage) error) error {
			if opts.ToolCallID == "a" {
				if err := emit(json.RawMessage(`"pending"`)); err != nil {
					return err
				}
			}
			out, err := gates.execute(ctx, input, opts)
			if err != nil {
				return err
			}
			if opts.ToolCallID == "a" {
				return failure
			}
			return emit(out)
		}}
		var events []TextStreamPart
		result := StreamText(ctx, model, WithModelMessages(messages...), WithTools(ToolSet{"tool": tool}),
			WithToolCallConcurrency(1), WithStopWhen(StepCountIs(2)),
			OnChunk(func(state OnChunkState) {
				switch state.Chunk.(type) {
				case StreamToolResult, StreamToolError:
					events = append(events, state.Chunk)
				}
			}),
		)
		synctest.Wait()
		require.Equal(t, []string{"a"}, gates.takeStarted())
		require.Len(t, events, 1)
		prelim, ok := events[0].(StreamToolResult)
		require.True(t, ok)
		assert.True(t, prelim.Preliminary)
		assert.Equal(t, "a", prelim.ToolCallID)
		close(gates.releases["a"])
		synctest.Wait()
		require.Equal(t, []string{"b"}, gates.takeStarted())
		require.Len(t, events, 2)
		toolError, ok := events[1].(StreamToolError)
		require.True(t, ok)
		assert.ErrorIs(t, toolError.Error, failure)
		close(gates.releases["b"])
		result.Wait()
		require.NoError(t, result.Err())
		assert.Equal(t, []string{"a", "b"}, *promptOrder)
		assert.Len(t, events, 4)
	})
}

func TestToolCallConcurrency_InvalidLimit(t *testing.T) {
	for _, limit := range []int{0, -1} {
		model, messages, _ := toolConcurrencyModel(true, "a")
		var executions int
		tools := WithTools(ToolSet{"tool": Tool{Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			executions++
			return json.RawMessage(`{}`), nil
		}}})
		input := WithModelMessages(messages...)
		option := WithToolCallConcurrency(limit)
		stream := StreamText(t.Context(), model, tools, input, option)
		stream.Wait()
		require.ErrorContains(t, stream.Err(), "toolCallConcurrency must be >= 1")
		_, err := GenerateText(t.Context(), model, tools, input, option)
		require.ErrorContains(t, err, "toolCallConcurrency must be >= 1")
		agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(tools, input, WithToolCallConcurrency(1)))
		_, err = agent.Generate(t.Context(), WithAgentOptions(option))
		require.ErrorContains(t, err, "toolCallConcurrency must be >= 1")
		assert.Zero(t, model.callCount)
		assert.Zero(t, executions)
	}
}

func TestToolCallConcurrency_IndependentGenerations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		model := &statelessToolConcurrencyModel{}
		tool := Tool{Execute: func(ctx context.Context, input json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
			return opts.Context.(*toolExecutionGates).execute(ctx, input, opts)
		}}
		agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithToolCallConcurrency(1),
			WithStopWhen(StepCountIs(1)), WithTools(ToolSet{"tool": tool})))
		start := func() (*toolExecutionGates, *StreamTextResult) {
			gates := newToolExecutionGates("a", "b")
			return gates, agent.Stream(ctx, WithAgentPrompt("Run both tools."), WithAgentRuntimeContext(gates))
		}
		first, firstResult := start()
		second, secondResult := start()
		synctest.Wait()
		require.Equal(t, []string{"a"}, first.takeStarted())
		require.Equal(t, []string{"a"}, second.takeStarted())
		close(second.releases["a"])
		synctest.Wait()
		require.Empty(t, first.takeStarted())
		require.Equal(t, []string{"b"}, second.takeStarted())
		close(second.releases["b"])
		secondResult.Wait()
		close(first.releases["a"])
		synctest.Wait()
		require.Equal(t, []string{"b"}, first.takeStarted())
		close(first.releases["b"])
		firstResult.Wait()
		require.NoError(t, firstResult.Err())
		require.NoError(t, secondResult.Err())
	})
}

type toolExecutionGates struct {
	started  chan string
	releases map[string]chan struct{}
}

func newToolExecutionGates(ids ...string) *toolExecutionGates {
	g := &toolExecutionGates{started: make(chan string, len(ids)), releases: make(map[string]chan struct{}, len(ids))}
	for _, id := range ids {
		g.releases[id] = make(chan struct{})
	}
	return g
}

func (g *toolExecutionGates) execute(ctx context.Context, _ json.RawMessage, opts ToolExecutionOptions) (json.RawMessage, error) {
	g.started <- opts.ToolCallID
	select {
	case <-g.releases[opts.ToolCallID]:
		return json.RawMessage(`{"ok":true}`), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *toolExecutionGates) takeStarted() []string {
	started := make([]string, 0, len(g.started))
	for len(g.started) > 0 {
		started = append(started, <-g.started)
	}
	return started
}

func toolConcurrencyModel(resume bool, ids ...string) (*mockModel, []provider.Message, *[]string) {
	messages := []provider.Message{provider.UserText("Run the tools.")}
	if resume {
		var assistant, responses []provider.ContentPart
		for _, id := range ids {
			assistant = append(assistant, provider.ToolCallPart(id, "tool", json.RawMessage(`{}`)), provider.ToolApprovalRequestPart("approve-"+id, id, false))
			responses = append(responses, provider.ToolApprovalResponsePart("approve-"+id, true, ""))
		}
		slices.Reverse(responses)
		messages = append(messages, provider.NewAssistantMessage(assistant...), provider.NewToolMessage(responses...))
	}
	var promptOrder []string
	calls := 0
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		calls++
		if !resume && calls == 1 {
			return &provider.StreamResult{Stream: toolConcurrencyStream(ids...)}, nil
		}
		for _, msg := range opts.Prompt {
			for _, part := range msg.Content {
				if part.Type == provider.ContentPartTypeToolResult {
					promptOrder = append(promptOrder, part.ToolCallID)
				}
			}
		}
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	return model, messages, &promptOrder
}

type statelessToolConcurrencyModel struct{ mockModel }

func (statelessToolConcurrencyModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	return &provider.StreamResult{Stream: toolConcurrencyStream("a", "b")}, nil
}

func toolConcurrencyStream(ids ...string) <-chan provider.StreamPart {
	stream := make(chan provider.StreamPart, len(ids)+1)
	for _, id := range ids {
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: id, ToolName: "tool", Input: `{}`}
	}
	stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonToolCalls}}
	close(stream)
	return stream
}
