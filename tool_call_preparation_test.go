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

func TestToolOrder(t *testing.T) {
	t.Run("default alphabetical", func(t *testing.T) {
		var got []string
		model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
			got = toolNames(opts.Tools)
			return &provider.StreamResult{Stream: textStreamParts("done")}, nil
		}}
		result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")), WithTools(ToolSet{"b": {}, "a": {}}))
		result.Wait()
		require.NoError(t, result.Err())
		assert.Equal(t, []string{"a", "b"}, got)
	})

	t.Run("partial order after active tools and routing", func(t *testing.T) {
		var orders [][]string
		model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
			orders = append(orders, toolNames(opts.Tools))
			if len(orders) == 4 {
				return &provider.StreamResult{Stream: textStreamParts("done")}, nil
			}
			return &provider.StreamResult{Stream: toolCallStreamParts("b", `{}`)}, nil
		}}
		result := StreamText(t.Context(), model,
			WithModelMessages(provider.UserText("test")),
			WithTools(ToolSet{
				"a": {}, "c": {}, "d": {}, "routed": {}, "inactive": {},
				"b": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					return json.RawMessage(`true`), nil
				}},
			}),
			WithToolRoutes(ToolRoutes{"routed": {}}),
			WithToolOrder("d", "routed", "inactive", "unknown", "c", "d"),
			WithActiveTools("c", "d", "routed", "b", "a"),
			WithStopWhen(StepCountIs(4)),
			WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
				switch state.StepNumber {
				case 1:
					return &PrepareStepResult{ActiveTools: []string{"d", "c", "b"}, ToolOrder: []string{"a", "c"}}, nil
				case 2:
					return &PrepareStepResult{ToolOrder: []string{}}, nil
				default:
					return nil, nil
				}
			}),
		)
		result.Wait()
		require.NoError(t, result.Err())
		assert.Equal(t, [][]string{{"d", "c", "a", "b"}, {"c", "b", "d"}, {"a", "b", "c", "d"}, {"d", "c", "a", "b"}}, orders)
	})
}

func TestToolCallPreparation_AcrossEntryPoints(t *testing.T) {
	for _, entry := range []string{"stream", "generate", "agent stream", "agent generate"} {
		t.Run(entry, func(t *testing.T) {
			const (
				original = `{"value":"blocked"}`
				repaired = `{"value":" fixed "}`
				refined  = `{"value":"fixed"}`
			)
			var sequence []string
			var continued []provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Equal(t, []string{"lookup", "alpha"}, toolNames(opts.Tools))
				if opts.Prompt[len(opts.Prompt)-1].Role == provider.RoleTool {
					continued = opts.Prompt
					return &provider.StreamResult{Stream: textStreamParts("done")}, nil
				}
				return &provider.StreamResult{Stream: toolCallStreamParts("lookup", original)}, nil
			}}
			tools := ToolSet{"alpha": {}, "lookup": {
				InputSchema: testMustSchema(t, `{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
				ValidateInput: func(input json.RawMessage) error {
					if string(input) == original {
						sequence = append(sequence, "validate original")
						return errors.New("blocked value")
					}
					if string(input) == repaired {
						sequence = append(sequence, "validate repaired")
					} else {
						sequence = append(sequence, "validate refined")
						assert.JSONEq(t, refined, string(input))
					}
					return nil
				},
				OnInputAvailable: func(input json.RawMessage, _ ToolExecutionOptions) {
					sequence = append(sequence, "input available")
					assert.JSONEq(t, refined, string(input))
				},
				Execute: func(_ context.Context, input json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
					sequence = append(sequence, "execute")
					assert.JSONEq(t, refined, string(input))
					return input, nil
				},
			}}
			options := []Option{
				WithTools(tools), WithToolOrder("lookup"), WithStopWhen(StepCountIs(2)),
				WithModelMessages(provider.UserText("original prompt")),
				WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
					if state.StepNumber == 0 {
						return &PrepareStepResult{Context: "step context", Messages: []provider.Message{provider.UserText("updated prompt")}}, nil
					}
					return nil, nil
				}),
				WithRepairToolCall(func(_ context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error) {
					sequence = append(sequence, "repair")
					assert.Equal(t, "c1", opts.ToolCall.ToolCallID)
					assert.Equal(t, "lookup", opts.ToolCall.ToolName)
					assert.Equal(t, original, string(opts.ToolCall.Input))
					assert.ErrorContains(t, opts.Error, "blocked value")
					assert.NotEmpty(t, opts.Tools["lookup"].InputSchema.JSON())
					assert.Equal(t, []provider.Message{provider.UserText("updated prompt")}, opts.Messages)
					assert.Equal(t, "step context", opts.Context)
					return &ToolCallRepairResult{Input: json.RawMessage(repaired)}, nil
				}),
				WithRefineToolInput(map[string]RefineToolInputFunc{"lookup": func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
					sequence = append(sequence, "refine")
					assert.JSONEq(t, repaired, string(input))
					return json.RawMessage(refined), nil
				}}),
				OnToolCallStart(func(state OnToolCallStartState) {
					sequence = append(sequence, "start execution")
					assert.JSONEq(t, refined, string(state.ToolCall.Input))
				}),
				OnToolCallFinish(func(state OnToolCallFinishState) {
					sequence = append(sequence, "finish execution")
					assert.JSONEq(t, refined, string(state.ToolCall.Input))
				}),
			}
			var streamOpts []StreamOption
			var generateOpts []GenerateOption
			for _, opt := range options {
				streamOpts = append(streamOpts, opt)
				generateOpts = append(generateOpts, opt)
			}
			var history []provider.Message
			var steps []StepResult
			switch entry {
			case "generate", "agent generate":
				generate := func() (*GenerateTextResult, error) {
					if entry == "generate" {
						return GenerateText(t.Context(), model, generateOpts...)
					}
					agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithToolOrder("alpha")))
					return agent.Generate(t.Context(), WithAgentGenerateOptions(generateOpts...))
				}
				result, err := generate()
				require.NoError(t, err)
				history, steps = result.ResponseMessages, result.Steps
			default:
				stream := func() *StreamTextResult {
					if entry == "stream" {
						return StreamText(t.Context(), model, streamOpts...)
					}
					agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(streamOpts...))
					return agent.Stream(t.Context())
				}
				result := stream()
				var calls []StreamToolCall
				for part := range result.FullStream() {
					if call, ok := part.(StreamToolCall); ok {
						calls = append(calls, call)
					}
				}
				require.NoError(t, result.Err())
				require.Len(t, calls, 1)
				assert.JSONEq(t, refined, string(calls[0].Input))
				history, steps = result.ResponseMessages(), result.Steps()
			}
			assert.Equal(t, []string{"validate original", "repair", "validate repaired", "refine", "validate refined", "input available", "start execution", "execute", "finish execution"}, sequence)
			require.Len(t, steps, 2)
			require.Len(t, steps[0].ToolCalls, 1)
			assert.JSONEq(t, refined, string(steps[0].ToolCalls[0].Input))
			assert.JSONEq(t, refined, string(toolInputInHistory(t, history)))
			assert.JSONEq(t, refined, string(toolInputInHistory(t, continued)))
		})
	}
}

func TestToolCallPreparation_InvalidCalls(t *testing.T) {
	callbackErr := errors.New("callback failed")
	for _, tc := range []struct {
		name      string
		modelTool string
		input     string
		repair    *ToolCallRepairResult
		repairErr error
		refined   json.RawMessage
		refineErr error
		want      string
		wantError string
		calls     [2]int
	}{
		{name: "unavailable repaired", modelTool: "missing", input: `{}`, repair: &ToolCallRepairResult{ToolName: "lookup", Input: json.RawMessage(`{"value":"ok"}`)}, refined: json.RawMessage(`{"value":"final"}`), want: `{"value":"final"}`, calls: [2]int{1, 1}},
		{name: "unavailable declined", modelTool: "missing", input: `{}`, want: `{}`, wantError: "unavailable tool 'missing'", calls: [2]int{1, 0}},
		{name: "repair callback error", modelTool: "lookup", input: `bad JSON`, repairErr: callbackErr, want: `"bad JSON"`, wantError: "repairing tool call", calls: [2]int{1, 0}},
		{name: "repair target is inactive", modelTool: "lookup", input: `bad JSON`, repair: &ToolCallRepairResult{ToolName: "inactive", Input: json.RawMessage(`{}`)}, want: `"bad JSON"`, wantError: "unavailable tool 'inactive'", calls: [2]int{1, 0}},
		{name: "invalid repair", modelTool: "lookup", input: `{}`, repair: &ToolCallRepairResult{Input: json.RawMessage(`{"value":5}`)}, want: `{}`, wantError: "invalid input for tool lookup", calls: [2]int{1, 0}},
		{name: "refinement callback error", modelTool: "lookup", input: `{"value":"ok"}`, refineErr: callbackErr, want: `{"value":"ok"}`, wantError: "refining input for tool", calls: [2]int{0, 1}},
		{name: "refinement corrupts input", modelTool: "lookup", input: `{"value":"ok"}`, refined: json.RawMessage(`bad JSON`), want: `{"value":"ok"}`, wantError: "invalid JSON", calls: [2]int{0, 1}},
		{name: "refinement fails schema", modelTool: "lookup", input: `{"value":"ok"}`, refined: json.RawMessage(`{"value":5}`), want: `{"value":"ok"}`, wantError: "invalid input for tool lookup", calls: [2]int{0, 1}},
		{name: "refinement fails custom validation", modelTool: "lookup", input: `{"value":"ok"}`, refined: json.RawMessage(`{"value":"blocked"}`), want: `{"value":"ok"}`, wantError: "blocked value", calls: [2]int{0, 1}},
		{name: "refinement after repair fails", modelTool: "lookup", input: `{"value":5}`, repair: &ToolCallRepairResult{Input: json.RawMessage(`{"value":"ok"}`)}, refineErr: callbackErr, want: `{"value":5}`, wantError: "refining input for tool", calls: [2]int{1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: toolCallStreamParts(tc.modelTool, tc.input)}, nil
			}}
			var hookCalls [2]int
			var executed json.RawMessage
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
				WithTools(ToolSet{"inactive": {}, "lookup": {
					Title:       "Lookup",
					InputSchema: testMustSchema(t, `{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
					ValidateInput: func(input json.RawMessage) error {
						if string(input) == `{"value":"blocked"}` {
							return errors.New("blocked value")
						}
						return nil
					},
					Execute: func(_ context.Context, input json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
						executed = input
						return json.RawMessage(`true`), nil
					},
				}}), WithActiveTools("lookup"),
				WithRepairToolCall(func(context.Context, ToolCallRepairOptions) (*ToolCallRepairResult, error) {
					hookCalls[0]++
					return tc.repair, tc.repairErr
				}),
				WithRefineToolInput(map[string]RefineToolInputFunc{"lookup": func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
					hookCalls[1]++
					input[0] = '['
					return tc.refined, tc.refineErr
				}}),
			)
			result.Wait()
			require.NoError(t, result.Err())
			assert.Equal(t, tc.calls, hookCalls)
			calls := result.ToolCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, "c1", calls[0].ToolCallID)
			assert.JSONEq(t, tc.want, string(calls[0].Input))
			if tc.wantError != "" {
				assert.Equal(t, tc.modelTool, calls[0].ToolName)
				assert.True(t, calls[0].Invalid)
				assert.ErrorContains(t, calls[0].Error, tc.wantError)
				assert.Empty(t, executed)
				if tc.repairErr != nil || tc.refineErr != nil {
					assert.ErrorIs(t, calls[0].Error, callbackErr)
				}
			} else {
				assert.Equal(t, "lookup", calls[0].ToolName)
				assert.Equal(t, "Lookup", calls[0].Title)
				assert.False(t, calls[0].Invalid)
				assert.JSONEq(t, tc.want, string(executed))
				assert.JSONEq(t, tc.want, string(toolInputInHistory(t, result.ResponseMessages())))
			}
		})
	}
}

func TestToolCallPreparation_RepairRequiresProviderDefinition(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   UserToolType
		routes ToolRoutes
	}{
		{name: "route hidden", routes: ToolRoutes{"target": {}}},
		{name: "unsupported tool type", kind: UserToolType("unsupported")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				assert.Equal(t, []string{"visible"}, toolNames(opts.Tools))
				return &provider.StreamResult{Stream: toolCallStreamParts("missing", `{}`)}, nil
			}}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
				WithTools(ToolSet{
					"visible": {},
					"target": {Type: tc.kind, Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						t.Error("unadvertised tool executed")
						return nil, nil
					}},
				}), WithToolRoutes(tc.routes),
				WithRepairToolCall(func(_ context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error) {
					assert.NotContains(t, opts.Tools, "target")
					return &ToolCallRepairResult{ToolName: "target", Input: json.RawMessage(`{}`)}, nil
				}),
			)
			result.Wait()
			require.NoError(t, result.Err())
			calls := result.ToolCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, "missing", calls[0].ToolName)
			assert.True(t, calls[0].Invalid)
			assert.ErrorContains(t, calls[0].Error, "unavailable tool 'target'")
		})
	}
}

func TestToolCallPreparation_RepairValidatesExecutionTool(t *testing.T) {
	errBound := errors.New("bound caller rejects input")
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		assert.Equal(t, []string{"runner"}, toolNames(opts.Tools))
		return &provider.StreamResult{Stream: toolCallStreamParts("runner", `invalid`)}, nil
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")), WithToolRoutes(ToolRoutes{}),
		WithTools(ToolSet{"runner": {Caller: &ToolCaller{
			Type: ToolCallerLocal,
			Bind: func(ToolSet) Tool {
				return Tool{
					ValidateInput: func(json.RawMessage) error { return errBound },
					Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						t.Error("bound validation was bypassed")
						return nil, nil
					},
				}
			},
			PrepareModelMessage: func(ToolSet) *string { return new("available runner") },
		}}}),
		WithRepairToolCall(func(_ context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error) {
			assert.Contains(t, opts.Tools, "runner")
			assert.Nil(t, opts.Tools["runner"].ValidateInput)
			return &ToolCallRepairResult{Input: json.RawMessage(`{}`)}, nil
		}),
	)
	result.Wait()
	require.NoError(t, result.Err())
	calls := result.ToolCalls()
	require.Len(t, calls, 1)
	assert.True(t, calls[0].Invalid)
	assert.ErrorIs(t, calls[0].Error, errBound)
}

func TestToolCallPreparation_ProviderExecutedRepair(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement string
		repairInput string
		wantInput   string
		wantError   string
	}{
		{"keep provider tool identity", "", `{"value":"fixed"}`, `{"value":"fixed"}`, ""},
		{"reject provider tool rename", "lookup", `{"value":"fixed"}`, `{"value":42}`, "cannot rename a provider-executed tool"},
		{"still validate a hidden provider tool", "", `{"value":23}`, `{"value":42}`, "invalid input for tool remote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				stream := make(chan provider.StreamPart, 3)
				stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "c1", ToolName: "remote", Input: `{"value":42}`, ProviderExecuted: true}
				stream <- provider.StreamPart{Type: provider.PartToolResult, ToolCallID: "c1", ToolName: "remote", Result: json.RawMessage(`"provider result"`), ProviderExecuted: true}
				stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
				close(stream)
				return &provider.StreamResult{Stream: stream}, nil
			}}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
				WithTools(ToolSet{"lookup": {}, "remote": {
					InputSchema: testMustSchema(t, `{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
					ToModelOutput: func(out ToolOutputContext) (*provider.ToolResultOutput, error) {
						assert.JSONEq(t, tc.wantInput, string(out.Input))
						return &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "converted"}, nil
					},
				}}), WithToolRoutes(ToolRoutes{"remote": {}}),
				WithRepairToolCall(func(_ context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error) {
					assert.NotContains(t, opts.Tools, "remote")
					return &ToolCallRepairResult{ToolName: tc.replacement, Input: json.RawMessage(tc.repairInput)}, nil
				}),
			)
			result.Wait()
			require.NoError(t, result.Err())
			calls := result.ToolCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, "remote", calls[0].ToolName)
			assert.Equal(t, "c1", calls[0].ToolCallID)
			assert.True(t, calls[0].ProviderExecuted)
			assert.Equal(t, tc.wantError != "", calls[0].Invalid)
			if tc.wantError != "" {
				assert.ErrorContains(t, calls[0].Error, tc.wantError)
			}
			history := result.ResponseMessages()
			require.Len(t, history, 1)
			require.Len(t, history[0].Content, 2)
			call, output := history[0].Content[0], history[0].Content[1]
			assert.Equal(t, "remote", call.ToolName)
			assert.Equal(t, "remote", output.ToolName)
			assert.Equal(t, call.ToolCallID, output.ToolCallID)
			assert.JSONEq(t, tc.wantInput, string(call.Input))
			require.NotNil(t, output.Output)
			assert.Equal(t, "converted", output.Output.Text)
		})
	}
}

func TestToolCallPreparation_RepairCannotChangeOriginalKind(t *testing.T) {
	dynamic := true
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		stream := make(chan provider.StreamPart, 3)
		stream <- provider.StreamPart{Type: provider.PartToolInputStart, ID: "c1", ToolName: "hosted", ProviderExecuted: true, Dynamic: &dynamic}
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "c1", ToolName: "hosted", ProviderExecuted: true, Dynamic: &dynamic, Input: "invalid"}
		stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
		close(stream)
		return &provider.StreamResult{Stream: stream}, nil
	}}
	result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")), WithTools(ToolSet{}),
		WithRepairToolCall(func(_ context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error) {
			if opts.ToolCall.Dynamic != nil {
				*opts.ToolCall.Dynamic = false
			}
			return &ToolCallRepairResult{Input: json.RawMessage(`{}`)}, nil
		}),
	)
	var inputChunks []UIMessageChunk
	for chunk := range result.ToUIMessageStream() {
		if chunk.Type == ChunkToolInputStart || chunk.Type == ChunkToolInputAvailable {
			inputChunks = append(inputChunks, chunk)
		}
	}
	require.NoError(t, result.Err())
	require.Len(t, inputChunks, 2)
	for _, chunk := range inputChunks {
		require.NotNil(t, chunk.Dynamic)
		assert.True(t, *chunk.Dynamic)
	}
	assert.True(t, dynamic)
	require.Len(t, result.ToolCalls(), 1)
	require.NotNil(t, result.ToolCalls()[0].Dynamic)
	assert.True(t, *result.ToolCalls()[0].Dynamic)
}

func TestToolCallPreparation_WithheldCalls(t *testing.T) {
	for _, input := range []string{`{}`, `invalid JSON`} {
		t.Run(input, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: toolCallStreamParts("lookup", input)}, nil
			}}
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
				WithTools(ToolSet{"lookup": {}}), WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceNone}),
				WithRepairToolCall(func(context.Context, ToolCallRepairOptions) (*ToolCallRepairResult, error) {
					t.Error("repair called for withheld tool call")
					return nil, nil
				}), WithRefineToolInput(map[string]RefineToolInputFunc{"lookup": func(context.Context, json.RawMessage) (json.RawMessage, error) {
					t.Error("refinement called for withheld tool call")
					return nil, nil
				}}),
			)
			result.Wait()
			assert.ErrorContains(t, result.Err(), "tool choice was none")
			assert.Empty(t, result.ToolCalls())
		})
	}
}

func TestToolCallPreparation_CancelRepair(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan context.Context, 1)
	unblock := make(chan struct{})
	defer close(unblock)
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("lookup", "invalid")}, nil
	}}
	result := StreamText(ctx, model, WithModelMessages(provider.UserText("test")),
		WithTools(ToolSet{"lookup": {}}),
		WithRepairToolCall(func(repairCtx context.Context, _ ToolCallRepairOptions) (*ToolCallRepairResult, error) {
			started <- repairCtx
			<-unblock
			return nil, errors.New("late failure")
		}),
	)
	select {
	case repairCtx := <-started:
		cancel()
		<-repairCtx.Done()
	case <-time.After(5 * time.Second):
		t.Fatal("repair did not start")
	}
	done := make(chan []TextStreamPart, 1)
	go func() {
		var parts []TextStreamPart
		for part := range result.FullStream() {
			parts = append(parts, part)
		}
		done <- parts
	}()
	select {
	case parts := <-done:
		require.NotEmpty(t, parts)
		assert.IsType(t, StreamAbort{}, parts[len(parts)-1])
		for _, part := range parts {
			assert.IsNotType(t, StreamToolCall{}, part)
			assert.IsNotType(t, StreamToolError{}, part)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled stream did not close while repair was pending")
	}
}

func TestToolCallPreparation_CancelRefinement(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total time.Duration
	}{
		{name: "caller cancellation"},
		{name: "total timeout", total: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				started := make(chan struct{})
				unblock := make(chan struct{})
				defer close(unblock)
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: toolCallStreamParts("lookup", `{}`)}, nil
				}}
				result := StreamText(ctx, model, WithModelMessages(provider.UserText("test")), WithTimeout(TimeoutConfig{Total: tc.total}),
					WithTools(ToolSet{"lookup": {}}), WithRefineToolInput(map[string]RefineToolInputFunc{
						"lookup": func(context.Context, json.RawMessage) (json.RawMessage, error) {
							close(started)
							<-unblock
							return json.RawMessage(`{"late":true}`), nil
						},
					}),
				)
				stream := result.FullStream()
				<-started
				if tc.total == 0 {
					cancel()
				} else {
					time.Sleep(tc.total)
				}
				synctest.Wait()
				var last TextStreamPart
				for {
					select {
					case part, ok := <-stream:
						if !ok {
							assert.IsType(t, StreamAbort{}, last)
							return
						}
						assert.IsNotType(t, StreamToolCall{}, part)
						last = part
					default:
						require.FailNow(t, "stream did not close while refinement was pending")
					}
				}
			})
		})
	}
}

func TestToolCallPreparation_SignedApproval(t *testing.T) {
	const refined = `{"value":"fixed"}`
	var refinedCalls int
	var executed json.RawMessage
	tools := ToolSet{"lookup": {
		NeedsApproval: ApprovalRequired(),
		InputSchema:   testMustSchema(t, `{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
		Execute: func(_ context.Context, input json.RawMessage, _ ToolExecutionOptions) (json.RawMessage, error) {
			executed = input
			return input, nil
		},
	}}
	refine := WithRefineToolInput(map[string]RefineToolInputFunc{"lookup": func(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
		refinedCalls++
		return json.RawMessage(refined), nil
	}})
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("lookup", `{"value":" fixed "}`)}, nil
	}}
	user := provider.UserText("test")
	secret := WithToolApprovalSecret("test signing secret")
	first := StreamText(t.Context(), model, WithModelMessages(user), WithTools(tools), refine, secret)
	first.Wait()
	require.NoError(t, first.Err())
	require.Equal(t, 1, refinedCalls)
	require.Empty(t, executed)
	history := first.ResponseMessages()
	assert.JSONEq(t, refined, string(toolInputInHistory(t, history)))
	var approval provider.ContentPart
	for _, m := range history {
		for _, part := range m.Content {
			if part.Type == provider.ContentPartTypeToolApprovalRequest {
				approval = part
			}
		}
	}
	require.NotEmpty(t, approval.Signature)
	valid, err := verifyToolApprovalSignature([]byte("test signing secret"), approval.Signature, approval.ApprovalID, "c1", "lookup", json.RawMessage(refined))
	require.NoError(t, err)
	assert.True(t, valid)

	followup := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	messages := append([]provider.Message{user}, history...)
	messages = append(messages, provider.NewToolMessage(provider.ToolApprovalResponsePart(approval.ApprovalID, true, "")))
	second := StreamText(t.Context(), followup, WithModelMessages(messages...), WithTools(tools), refine, secret)
	second.Wait()
	require.NoError(t, second.Err())
	assert.Equal(t, 1, refinedCalls)
	assert.JSONEq(t, refined, string(executed))
}

func toolInputInHistory(t *testing.T, messages []provider.Message) json.RawMessage {
	t.Helper()
	for _, message := range messages {
		for _, part := range message.Content {
			if part.Type == provider.ContentPartTypeToolCall {
				return part.Input
			}
		}
	}
	require.FailNow(t, "no tool call in response history")
	return nil
}
