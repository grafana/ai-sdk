package aisdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const systemMessageRejection = "System messages are not allowed in the prompt or messages fields. Use the instructions option instead."

func TestPromptSystemMessages_Default(t *testing.T) {
	messages := []provider.Message{provider.UserText("Hello"), provider.NewSystemMessage("Be brief.")}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		run  func(*mockModel) error
	}{
		{"StreamText", func(m *mockModel) error {
			result := StreamText(ctx, m, WithModelMessages(messages...))
			for range result.FullStream() {
			}
			return result.Err()
		}},
		{"GenerateText", func(m *mockModel) error {
			_, err := GenerateText(ctx, m, WithModelMessages(messages...))
			return err
		}},
		{"Agent Stream", func(m *mockModel) error {
			result := NewToolLoopAgent(m).Stream(ctx, WithAgentModelMessages(messages...))
			for range result.FullStream() {
			}
			return result.Err()
		}},
		{"Agent Generate", func(m *mockModel) error {
			_, err := NewToolLoopAgent(m).Generate(ctx, WithAgentModelMessages(messages...))
			return err
		}},
		{"PrepareStep replacement", func(m *mockModel) error {
			_, err := GenerateText(ctx, m, WithModelMessages(provider.UserText("Hello")),
				WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
					return &PrepareStepResult{Messages: messages}, nil
				}))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: finishStreamParts()}, nil
			}}
			assert.ErrorContains(t, tc.run(model), systemMessageRejection)
			assert.Zero(t, model.callCount)
		})
	}
}

func TestPromptSystemMessages_ConvertedUI(t *testing.T) {
	ui := []UIMessage{
		{ID: "s1", Role: RoleSystem, Parts: []Part{TextPart{Text: "Be brief."}}},
		{ID: "u1", Role: RoleUser, Parts: []Part{TextPart{Text: "Hello"}}},
	}
	messages, err := ConvertToModelMessages(ui)
	require.NoError(t, err)
	require.Len(t, messages, 2)
	assert.Equal(t, provider.RoleSystem, messages[0].Role)

	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: finishStreamParts()}, nil
	}}
	_, err = GenerateText(context.Background(), model, WithModelMessages(messages...))
	assert.ErrorContains(t, err, systemMessageRejection)
	_, err = GenerateText(context.Background(), model, WithMessages(ui...))
	assert.ErrorContains(t, err, systemMessageRejection)
	assert.Zero(t, model.callCount)
}

func TestPromptSystemMessages_OptInSurvivesRetry(t *testing.T) {
	original := []provider.Message{provider.NewSystemMessage("Initial"), provider.UserText("Hello")}
	replacement := []provider.Message{provider.UserText("Hello"), provider.NewSystemMessage("Step")}
	var prompts [][]provider.Message
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		prompts = append(prompts, opts.Prompt)
		if len(prompts) == 1 {
			return nil, retryableAPIError("transient", nil)
		}
		return &provider.StreamResult{Stream: textStreamParts("done")}, nil
	}}
	result := StreamText(context.Background(), model, WithModelMessages(original...), WithAllowSystemInMessages(true),
		WithMaxRetries(1), fastRetryTiming, WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{Messages: replacement}, nil
		}),
	)
	for range result.FullStream() {
	}
	require.NoError(t, result.Err())
	assert.Equal(t, "done", result.Text())
	assert.Equal(t, [][]provider.Message{replacement, replacement}, prompts)
}

func TestPromptSystemMessages_AgentOverrides(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		setting bool
		call    AgentOption
		allowed bool
	}{
		{name: "inherited", setting: true, allowed: true},
		{name: "enabled per call", call: WithAgentOptions(WithAllowSystemInMessages(true)), allowed: true},
		{name: "disabled per call", setting: true, call: WithAgentOptions(WithAllowSystemInMessages(false))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := []provider.Message{provider.NewSystemMessage("Be brief."), provider.UserText("Hello")}
			var prompts [][]provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				prompts = append(prompts, opts.Prompt)
				return &provider.StreamResult{Stream: finishStreamParts()}, nil
			}}
			agent := NewToolLoopAgent(model, WithToolLoopAgentOptions(WithAllowSystemInMessages(tc.setting)))
			streamOpts := []AgentStreamOption{WithAgentModelMessages(want...)}
			generateOpts := []AgentGenerateOption{WithAgentModelMessages(want...)}
			if tc.call != nil {
				streamOpts = append(streamOpts, tc.call)
				generateOpts = append(generateOpts, tc.call)
			}
			result := agent.Stream(ctx, streamOpts...)
			for range result.FullStream() {
			}
			_, generateErr := agent.Generate(ctx, generateOpts...)
			if tc.allowed {
				assert.NoError(t, result.Err())
				assert.NoError(t, generateErr)
				assert.Equal(t, [][]provider.Message{want, want}, prompts)
			} else {
				assert.ErrorContains(t, result.Err(), systemMessageRejection)
				assert.ErrorContains(t, generateErr, systemMessageRejection)
				assert.Empty(t, prompts)
			}
		})
	}
}

func TestPromptSystemMessages_LaterStep(t *testing.T) {
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: toolCallStreamParts("lookup", `{}`)}, nil
	}}
	_, err := GenerateText(context.Background(), model,
		WithModelMessages(provider.UserText("Hello")),
		WithTools(ToolSet{"lookup": {
			InputSchema: testMustSchema(t, `{"type":"object"}`),
			Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"ok"`), nil
			},
		}}),
		WithStopWhen(StepCountIs(2)),
		WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			if state.StepNumber == 0 {
				return nil, nil
			}
			return &PrepareStepResult{Messages: []provider.Message{provider.NewSystemMessage("Be brief.")}}, nil
		}),
	)
	assert.ErrorContains(t, err, systemMessageRejection)
	assert.Equal(t, 1, model.callCount)
}

func TestPromptSystemMessages_PrepareStepSnapshot(t *testing.T) {
	var prompt []provider.Message
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		prompt = opts.Prompt
		return &provider.StreamResult{Stream: finishStreamParts()}, nil
	}}
	messages := []provider.Message{provider.UserText("Hello")}
	_, err := GenerateText(context.Background(), model, WithModelMessages(messages...),
		WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
			state.Messages[0] = provider.NewSystemMessage("Be brief.")
			return nil, nil
		}),
	)
	require.NoError(t, err)
	want := []provider.Message{provider.UserText("Hello")}
	assert.Equal(t, want, prompt)
	assert.Equal(t, want, messages)
}

func TestPromptSystemMessages_SourceSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement bool
	}{
		{name: "initial history"},
		{name: "step replacement", replacement: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := provider.UserText("Accepted history")
			messages := []provider.Message{want}
			var prompt []provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				prompt = opts.Prompt
				return &provider.StreamResult{Stream: finishStreamParts()}, nil
			}}
			opts := []GenerateOption{OnStepStart(func(OnStepStartState) { messages[0] = provider.UserText("Later edit") })}
			if tc.replacement {
				opts = append(opts, WithModelMessages(provider.UserText("Initial history")), WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
					return &PrepareStepResult{Messages: messages}, nil
				}))
			} else {
				opts = append(opts, WithModelMessages(messages...))
			}
			_, err := GenerateText(t.Context(), model, opts...)
			require.NoError(t, err)
			assert.Equal(t, []provider.Message{want}, prompt)
		})
	}
}

func TestPromptSystemMessages_ToolSnapshots(t *testing.T) {
	for _, name := range []string{"generic policy", "named policy", "tool approval"} {
		t.Run(name, func(t *testing.T) {
			want := provider.UserText("Hello")
			var prompts [][]provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				prompts = append(prompts, opts.Prompt)
				if len(prompts) == 1 {
					return &provider.StreamResult{Stream: toolCallStreamParts("lookup", `{}`)}, nil
				}
				return &provider.StreamResult{Stream: finishStreamParts()}, nil
			}}
			tool := Tool{
				InputSchema: testMustSchema(t, `{"type":"object"}`),
				Execute: func(_ context.Context, _ json.RawMessage, o ToolExecutionOptions) (json.RawMessage, error) {
					assert.Equal(t, want, o.Messages[0])
					o.Messages[0] = provider.UserText("Tool edit")
					return json.RawMessage(`"ok"`), nil
				},
			}
			var policy ToolApprovalPolicyConfig
			var checks int
			editHistory := func(messages []provider.Message) {
				checks++
				messages[0] = provider.UserText("Approval edit")
			}
			switch name {
			case "generic policy":
				policy = ToolApprovalFunc(func(o ToolApprovalOptions) (ToolApprovalDecision, error) {
					editHistory(o.Messages)
					return ToolApprovalDecision{Status: ToolApprovalApproved}, nil
				})
			case "named policy":
				policy = ToolApprovalMap{"lookup": ApprovalPolicyFunc(func(_ json.RawMessage, o ToolExecutionOptions) (ToolApprovalDecision, error) {
					editHistory(o.Messages)
					return ToolApprovalDecision{Status: ToolApprovalApproved}, nil
				})}
			case "tool approval":
				tool.NeedsApproval = ApprovalIf(func(_ json.RawMessage, o ToolExecutionOptions) (bool, error) {
					editHistory(o.Messages)
					return false, nil
				})
			}
			_, err := GenerateText(t.Context(), model,
				WithModelMessages(want), WithToolCallConcurrency(1), WithStopWhen(StepCountIs(2)),
				WithToolApproval(policy), WithTools(ToolSet{"lookup": tool}),
			)
			require.NoError(t, err)
			assert.Equal(t, 1, checks)
			require.Len(t, prompts, 2)
			assert.Equal(t, want, prompts[1][0])
		})
	}
}

func TestPromptSystemMessages_StartupLifecycle(t *testing.T) {
	model, messages, _ := toolConcurrencyModel(true, "a")
	var events []string
	var streamErr error
	result := StreamText(t.Context(), model,
		WithModelMessages(append([]provider.Message{provider.NewSystemMessage("Be brief.")}, messages...)...),
		WithTools(ToolSet{"tool": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
			events = append(events, "tool")
			return json.RawMessage(`"ok"`), nil
		}}}),
		OnStart(func(OnStartState) { events = append(events, "start") }),
		OnError(func(err error) { events = append(events, "error"); streamErr = err }),
		OnStepStart(func(OnStepStartState) { events = append(events, "step start") }),
		OnStepFinish(func(OnStepFinishState) { events = append(events, "step finish") }),
		OnFinish(func(OnFinishState) { events = append(events, "finish") }),
		OnAbort(func(OnAbortState) { events = append(events, "abort") }),
	)
	for range result.FullStream() {
	}
	assert.ErrorContains(t, streamErr, systemMessageRejection)
	assert.Equal(t, []string{"start", "error"}, events)
	assert.Zero(t, model.callCount)
}

func TestPromptSystemMessages_Instructions(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []GenerateOption
		want string
	}{
		{"initial instructions", []GenerateOption{WithInstructions("Initial")}, "Initial"},
		{"per-step system", []GenerateOption{WithSystem("Initial"), WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{System: []SystemModelMessage{{Content: "Step"}}}, nil
		})}, "Step"},
		{"whole-prompt replacement takes precedence", []GenerateOption{WithInstructions("Initial"), WithPrepareStep(func(PrepareStepState) (*PrepareStepResult, error) {
			return &PrepareStepResult{
				System:   []SystemModelMessage{{Content: "Step"}},
				Messages: []provider.Message{provider.UserText("Replacement")},
			}, nil
		})}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var prompt []provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				prompt = opts.Prompt
				return &provider.StreamResult{Stream: finishStreamParts()}, nil
			}}
			opts := append([]GenerateOption{WithModelMessages(provider.UserText("Hello"))}, tc.opts...)
			_, err := GenerateText(context.Background(), model, opts...)
			require.NoError(t, err)
			if tc.want == "" {
				assert.Equal(t, []provider.Message{provider.UserText("Replacement")}, prompt)
			} else {
				assert.Equal(t, []provider.Message{provider.NewSystemMessage(tc.want), provider.UserText("Hello")}, prompt)
			}
		})
	}
}
