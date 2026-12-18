package aisdk

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stoppedByTool() Tool {
	return Tool{Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
		return json.RawMessage(`"sunny"`), nil
	}}
}

func stoppedByResponse(reason provider.UnifiedFinishReason, tool, approval, providerExecuted bool) []provider.StreamPart {
	parts := []provider.StreamPart{{Type: provider.PartStreamStart}}
	if tool {
		parts = append(parts, provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call-1", ToolName: "weather", Input: `{}`, ProviderExecuted: providerExecuted})
	} else {
		parts = append(parts, provider.StreamPart{Type: provider.PartTextStart, ID: "text"}, provider.StreamPart{Type: provider.PartTextDelta, ID: "text", Delta: "sunny"}, provider.StreamPart{Type: provider.PartTextEnd, ID: "text"})
	}
	if approval {
		parts = append(parts, provider.StreamPart{Type: provider.PartToolApprovalRequest, ToolCallID: "call-1", ApprovalID: "approval-1"})
	}
	return append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: reason}})
}

func stoppedByModel(t *testing.T, responses ...[]provider.StreamPart) *mockModel {
	t.Helper()
	call := 0
	return &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		if call >= len(responses) {
			return nil, errors.New("unexpected extra model call")
		}
		parts := responses[call]
		call++
		stream := make(chan provider.StreamPart, len(parts))
		for _, part := range parts {
			stream <- part
		}
		close(stream)
		return &provider.StreamResult{Stream: stream}, nil
	}}
}

func TestStoppedBy_ResultSurfaces(t *testing.T) {
	answer := stoppedByResponse(provider.FinishReasonStop, false, false, false)
	call := stoppedByResponse(provider.FinishReasonToolCalls, true, false, false)
	cases := []struct {
		name      string
		responses [][]provider.StreamPart
		tools     ToolSet
		approval  ToolApprovalStatus
		limit     int
		want      StoppedBy
	}{
		{name: "final answer before matching step limit", responses: [][]provider.StreamPart{answer}, limit: 1, want: StoppedByModel},
		{name: "answer after tool", responses: [][]provider.StreamPart{call, answer}, tools: ToolSet{"weather": stoppedByTool()}, limit: 5, want: StoppedByModel},
		{name: "step limit", responses: [][]provider.StreamPart{call, call}, tools: ToolSet{"weather": stoppedByTool()}, limit: 2, want: StoppedByStopCondition},
		{name: "client tool without execute before matching limit", responses: [][]provider.StreamPart{call}, tools: ToolSet{"weather": {}}, limit: 1, want: StoppedByToolWithoutExecute},
		{name: "client approval before matching limit", responses: [][]provider.StreamPart{call}, tools: ToolSet{"weather": stoppedByTool()}, approval: ToolApprovalUserApproval, limit: 1, want: StoppedByApproval},
		{name: "provider approval", responses: [][]provider.StreamPart{stoppedByResponse(provider.FinishReasonToolCalls, true, true, true)}, tools: ToolSet{"weather": {Type: UserToolProvider}}, limit: 1, want: StoppedByApproval},
		{name: "automatic approval then answer", responses: [][]provider.StreamPart{call, answer}, tools: ToolSet{"weather": stoppedByTool()}, approval: ToolApprovalApproved, limit: 5, want: StoppedByModel},
		{name: "automatic denial then answer", responses: [][]provider.StreamPart{call, answer}, tools: ToolSet{"weather": stoppedByTool()}, approval: ToolApprovalDenied, limit: 5, want: StoppedByModel},
		{name: "automatic approval at limit", responses: [][]provider.StreamPart{call}, tools: ToolSet{"weather": stoppedByTool()}, approval: ToolApprovalApproved, limit: 1, want: StoppedByStopCondition},
		{name: "automatic denial at limit", responses: [][]provider.StreamPart{call}, tools: ToolSet{"weather": stoppedByTool()}, approval: ToolApprovalDenied, limit: 1, want: StoppedByStopCondition},
		{name: "automatic approval without execute", responses: [][]provider.StreamPart{call}, tools: ToolSet{"weather": {}}, approval: ToolApprovalApproved, limit: 1, want: StoppedByToolWithoutExecute},
		{name: "interrupted answer", responses: [][]provider.StreamPart{stoppedByResponse(provider.FinishReasonInterrupted, false, false, false)}, limit: 1, want: StoppedByModel},
	}
	for _, reason := range []provider.UnifiedFinishReason{provider.FinishReasonLength, provider.FinishReasonContentFilter, provider.FinishReasonError, provider.FinishReasonOther, provider.FinishReasonInterrupted} {
		for _, approval := range []ToolApprovalStatus{ToolApprovalNotApplicable, ToolApprovalUserApproval} {
			cases = append(cases, struct {
				name      string
				responses [][]provider.StreamPart
				tools     ToolSet
				approval  ToolApprovalStatus
				limit     int
				want      StoppedBy
			}{name: string(reason) + "/" + string(approval), responses: [][]provider.StreamPart{stoppedByResponse(reason, true, false, false)}, tools: ToolSet{"weather": stoppedByTool()}, approval: approval, limit: 1, want: StoppedByModel})
		}
	}
	for _, method := range []string{"stream", "generate", "agent stream", "agent generate"} {
		t.Run(method, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					model := stoppedByModel(t, tc.responses...)
					var finishes []OnFinishState
					opts := []Option{WithTools(tc.tools), WithStopWhen(StepCountIs(tc.limit)), OnFinish(func(state OnFinishState) { finishes = append(finishes, state) })}
					if tc.approval != "" && tc.approval != ToolApprovalNotApplicable {
						opts = append(opts, WithToolApproval(ToolApprovalFunc(func(ToolApprovalOptions) (ToolApprovalDecision, error) {
							return ToolApprovalDecision{Status: tc.approval}, nil
						})))
					}
					streamOpts := make([]StreamOption, len(opts))
					for i, opt := range opts {
						streamOpts[i] = opt
					}
					var cause StoppedBy
					switch method {
					case "generate", "agent generate":
						var result *GenerateTextResult
						var err error
						if method == "generate" {
							generateOpts := make([]GenerateOption, len(opts))
							for i, opt := range opts {
								generateOpts[i] = opt
							}
							result, err = GenerateText(t.Context(), model, generateOpts...)
						} else {
							result, err = NewToolLoopAgent(model, WithToolLoopAgentOptions(streamOpts...)).Generate(t.Context())
						}
						require.NoError(t, err)
						cause = result.StoppedBy
					default:
						var result *StreamTextResult
						if method == "stream" {
							result = StreamText(t.Context(), model, streamOpts...)
						} else {
							result = NewToolLoopAgent(model, WithToolLoopAgentOptions(streamOpts...)).Stream(t.Context())
						}
						var parts []StreamFinish
						for part := range result.FullStream() {
							switch finish := part.(type) {
							case StreamFinish:
								parts = append(parts, finish)
							}
						}
						require.NoError(t, result.Err())
						require.Len(t, parts, 1)
						assert.Equal(t, tc.want, parts[0].StoppedBy)
						var err error
						cause, err = result.StoppedBy()
						require.NoError(t, err)
					}
					assert.Equal(t, tc.want, cause)
					require.Len(t, finishes, 1)
					assert.Equal(t, tc.want, finishes[0].StoppedBy)
					assert.Equal(t, len(tc.responses), model.callCount)
				})
			}
		})
	}
}

func TestStoppedBy_AgentDefaultLimit(t *testing.T) {
	for _, method := range []string{"stream", "generate"} {
		t.Run(method, func(t *testing.T) {
			responses := make([][]provider.StreamPart, 20)
			for i := range responses {
				responses[i] = stoppedByResponse(provider.FinishReasonToolCalls, true, false, false)
			}
			model := stoppedByModel(t, responses...)
			agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithTools(ToolSet{"weather": stoppedByTool()})))
			if method == "generate" {
				result, err := agent.Generate(t.Context())
				require.NoError(t, err)
				assert.Len(t, result.Steps, 20)
				assert.Equal(t, StoppedByStopCondition, result.StoppedBy)
			} else {
				result := agent.Stream(t.Context())
				for range result.FullStream() {
				}
				cause, err := result.StoppedBy()
				require.NoError(t, err)
				assert.Len(t, result.Steps(), 20)
				assert.Equal(t, StoppedByStopCondition, cause)
			}
		})
	}
}

func TestStoppedBy_Abort(t *testing.T) {
	for _, timing := range []string{"tool", "step callback", "stop condition"} {
		for _, limit := range []int{1, 5} {
			t.Run(timing+"/"+strconv.Itoa(limit), func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				tool := stoppedByTool()
				if timing == "tool" {
					tool.Execute = func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
						cancel()
						return json.RawMessage(`"sunny"`), nil
					}
				}
				var finished, aborted int
				model := stoppedByModel(t, stoppedByResponse(provider.FinishReasonToolCalls, true, false, false))
				result := StreamText(ctx, model, WithTools(ToolSet{"weather": tool}),
					WithStopWhen(func(state StopConditionState) bool {
						if timing == "stop condition" {
							cancel()
						}
						return StepCountIs(limit)(state)
					}),
					OnStepFinish(func(OnStepFinishState) {
						if timing == "step callback" {
							cancel()
						}
					}),
					OnFinish(func(OnFinishState) { finished++ }), OnAbort(func(OnAbortState) { aborted++ }))
				for part := range result.FullStream() {
					switch part.(type) {
					case StreamFinish:
						assert.Fail(t, "aborted invocation emitted normal finish")
					}
				}
				cause, err := result.StoppedBy()
				assert.Empty(t, cause)
				assert.ErrorIs(t, err, context.Canceled)
				assert.Zero(t, finished)
				assert.Equal(t, 1, aborted)
				assert.Len(t, result.Steps(), 1)
				assert.Equal(t, 1, model.callCount)
			})
		}
	}
}

func TestStoppedBy_FailureBeforeFinish(t *testing.T) {
	failure := errors.New("provider unavailable")
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return nil, failure }}
	result := StreamText(t.Context(), model, WithMaxRetries(0))
	for range result.FullStream() {
	}
	cause, err := result.StoppedBy()
	assert.Empty(t, cause)
	assert.ErrorIs(t, err, failure)
}

func TestStoppedBy_UIFinishUnchanged(t *testing.T) {
	result := StreamText(t.Context(), stoppedByModel(t, stoppedByResponse(provider.FinishReasonStop, false, false, false)))
	var finish UIMessageChunk
	for chunk := range result.ToUIMessageStream() {
		if chunk.Type == ChunkFinish {
			finish = chunk
		}
	}
	require.Equal(t, ChunkFinish, finish.Type)
	raw, err := json.Marshal(finish)
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"finish","finishReason":"stop"}`, string(raw))
	cause, err := result.StoppedBy()
	require.NoError(t, err)
	assert.Equal(t, StoppedByModel, cause)
}

func TestStoppedBy_FinalizedStreamError(t *testing.T) {
	failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "provider stream error"})
	parts := stoppedByResponse(provider.FinishReasonStop, false, false, false)
	parts = append(parts, provider.StreamPart{Type: provider.PartError, APICallError: failure})
	result := StreamText(t.Context(), stoppedByModel(t, parts))
	for range result.FullStream() {
	}
	cause, err := result.StoppedBy()
	require.NoError(t, err)
	assert.Equal(t, StoppedByModel, cause)
	assert.ErrorIs(t, result.Err(), failure)
}

func TestModelStoppedBy_ApprovalClassification(t *testing.T) {
	for _, tc := range []struct {
		name      string
		approvals []ToolApprovalRequest
		want      StoppedBy
	}{
		{name: "no approval", want: StoppedByModel},
		{name: "automatic approval", approvals: []ToolApprovalRequest{{IsAutomatic: true}}, want: StoppedByModel},
		{name: "manual approval", approvals: []ToolApprovalRequest{{}}, want: StoppedByApproval},
		{name: "manual among automatic", approvals: []ToolApprovalRequest{{IsAutomatic: true}, {}}, want: StoppedByApproval},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, modelStoppedBy(StepResult{ToolApprovalRequests: tc.approvals}))
		})
	}
}
