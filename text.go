package aisdk

import (
	"encoding/json"
	"slices"

	"github.com/grafana/ai-sdk/provider"
)

// SystemModelMessage represents a segment of the system prompt.
type SystemModelMessage struct {
	Content         string                   `json:"content"`
	ProviderOptions provider.ProviderOptions `json:"providerOptions,omitempty"`
}

// ContentPart is the interface for structured content in a StepResult.
// NOT the same as UIMessage Part -- this is the model output side.
// Consumers type-switch on: TextContent, ReasoningContent, SourceContent,
// FileContent, ReasoningFileContent, CustomContent, ToolCallContent,
// ToolApprovalRequestContent, ToolApprovalResponseContent, ToolResultContent,
// ToolErrorContent.
type ContentPart interface {
	contentPart()
}

// TextContent represents generated text content.
type TextContent struct {
	Citations        []provider.Citation       `json:"citations,omitzero"`
	Text             string                    `json:"text"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

func (TextContent) contentPart() {}

// ReasoningContent represents generated reasoning text.
type ReasoningContent struct {
	Text             string                    `json:"text"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

func (ReasoningContent) contentPart() {}

// SourceContent represents a reference source.
type SourceContent struct {
	Source Source `json:"source"`
}

func (SourceContent) contentPart() {}

// FileContent represents a generated file.
type FileContent struct {
	File             GeneratedFile             `json:"file"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

func (FileContent) contentPart() {}

// ReasoningFileContent represents a file generated as part of model reasoning.
type ReasoningFileContent struct {
	File             GeneratedFile             `json:"file"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

func (ReasoningFileContent) contentPart() {}

// CustomContent carries provider-specific custom generated content.
type CustomContent struct {
	Kind             string                    `json:"kind"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

func (CustomContent) contentPart() {}

// ToolCallContent represents a tool call in the generated content.
type ToolCallContent struct {
	ToolCallID       string                    `json:"toolCallId"`
	ToolName         string                    `json:"toolName"`
	Input            json.RawMessage           `json:"input"`
	Invalid          bool                      `json:"-"`
	Error            error                     `json:"-"`
	ProviderExecuted bool                      `json:"providerExecuted,omitempty"`
	Dynamic          *bool                     `json:"dynamic,omitempty"`
	Title            string                    `json:"title,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
	ToolMetadata     json.RawMessage           `json:"toolMetadata,omitempty"`
}

func (ToolCallContent) contentPart() {}

// ToolApprovalRequestContent represents a request for approval before tool execution.
type ToolApprovalRequestContent struct {
	ToolApprovalRequest
}

func (ToolApprovalRequestContent) contentPart() {}

// ToolApprovalResponseContent represents an approval decision for a tool call.
type ToolApprovalResponseContent struct {
	ToolApprovalResponse
}

func (ToolApprovalResponseContent) contentPart() {}

// ToolResultContent represents a tool execution result in the generated content.
type ToolResultContent struct {
	ToolCallID       string                    `json:"toolCallId"`
	ToolName         string                    `json:"toolName"`
	Input            json.RawMessage           `json:"input"`
	Output           json.RawMessage           `json:"output"`
	ProviderExecuted bool                      `json:"providerExecuted,omitempty"`
	Dynamic          *bool                     `json:"dynamic,omitempty"`
	Preliminary      bool                      `json:"preliminary,omitempty"`
	Title            string                    `json:"title,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
	ToolMetadata     json.RawMessage           `json:"toolMetadata,omitempty"`
}

func (ToolResultContent) contentPart() {}

// ToolErrorContent represents a failed tool execution in the generated content.
type ToolErrorContent struct {
	ToolCallID       string                    `json:"toolCallId"`
	ToolName         string                    `json:"toolName"`
	Input            json.RawMessage           `json:"input"`
	Error            any                       `json:"-"`
	ProviderExecuted bool                      `json:"providerExecuted,omitempty"`
	Dynamic          *bool                     `json:"dynamic,omitempty"`
	Title            string                    `json:"title,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
	ToolMetadata     json.RawMessage           `json:"toolMetadata,omitempty"`
}

func (ToolErrorContent) contentPart() {}

// ResponseMetadata carries metadata about the provider response.
//
// Messages holds the assistant + tool messages produced from this step's
// content via [ToResponseMessages]. It mirrors upstream's
// `result.response.messages` semantics — the next-call message tail that
// consumers can append to their prompt to continue the conversation. The
// field is in-process only (json:"-") and is not transported on any wire.
type ResponseMetadata struct {
	provider.ResponseMetadata
	Headers  map[string]string  `json:"headers,omitempty"`
	Messages []provider.Message `json:"-"`
}

// StepModel identifies which provider and model were used for a step.
type StepModel struct {
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

// StepType identifies the kind of orchestration step.
type StepType string

const (
	StepTypeInitial    StepType = "initial"
	StepTypeToolResult StepType = "tool-result"
)

// StepResult contains per-step data from the StreamText orchestration loop.
// StepNumber is the zero-based index in the recorded steps for this call.
// ToolResults lists final results, not tool errors, denials, or preliminary outputs.
type StepResult struct {
	StepNumber            int               `json:"stepNumber"`
	StepType              StepType          `json:"stepType"`
	Model                 StepModel         `json:"model"`
	Text                  string            `json:"text"`
	ReasoningText         string            `json:"reasoningText,omitempty"`
	Reasoning             []ReasoningOutput `json:"reasoning,omitempty"`
	Content               []ContentPart     `json:"-"`
	responseContent       []provider.ContentPart
	responseCitations     map[int][]provider.Citation
	ToolCalls             []ToolCall                `json:"toolCalls,omitempty"`
	ToolApprovalRequests  []ToolApprovalRequest     `json:"toolApprovalRequests,omitempty"`
	ToolApprovalResponses []ToolApprovalResponse    `json:"toolApprovalResponses,omitempty"`
	ToolResults           []ToolResult              `json:"toolResults,omitempty"`
	Files                 []GeneratedFile           `json:"files,omitempty"`
	Sources               []Source                  `json:"sources,omitempty"`
	FinishReason          provider.FinishReason     `json:"finishReason"`
	IsContinued           bool                      `json:"isContinued,omitempty"`
	Usage                 provider.Usage            `json:"usage"`
	Warnings              []provider.Warning        `json:"warnings,omitempty"`
	Request               provider.RequestMetadata  `json:"request,omitempty"`
	Response              ResponseMetadata          `json:"response,omitempty"`
	ProviderMetadata      provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

// OnStartState is passed to the OnStart callback.
type OnStartState struct{}

// OnStepStartState is passed to the OnStepStart callback.
// StepNumber is the zero-based index of the model step about to start.
type OnStepStartState struct {
	StepNumber int
	Model      StepModel
}

// OnStepFinishState is passed to the OnStepFinish callback.
type OnStepFinishState struct {
	StepResult
}

// OnFinishState is passed to the OnFinish callback after all steps complete.
// The embedded StepResult follows the collected result projection: Content,
// ToolCalls, ToolResults, Files, Sources and Warnings cover every step in
// order, Usage is the total usage, and the remaining fields describe the
// final step. ResponseMessages holds the full generated message history.
type OnFinishState struct {
	StepResult
	Steps            []StepResult
	TotalUsage       provider.Usage
	ResponseMessages []provider.Message
}

// OnAbortState is passed to the OnAbort callback when the stream is cancelled.
type OnAbortState struct {
	Steps []StepResult
}

// OnChunkState is passed to the OnChunk callback.
type OnChunkState struct {
	Chunk TextStreamPart
}

// OnToolCallStartState is passed to the OnToolCallStart callback.
// StepNumber is the zero-based index of the model step that requested the
// tool call. If an approved call from the input history executes before the
// first model step, StepNumber is -1 and Model is the zero StepModel.
type OnToolCallStartState struct {
	StepNumber int
	Model      StepModel
	ToolCall   ToolCall
	Messages   []provider.Message
}

// OnToolCallFinishState is passed to the OnToolCallFinish callback.
// StepNumber and Model use the same attribution as OnToolCallStartState.
// Either Output+Success=true or Error+Success=false.
type OnToolCallFinishState struct {
	StepNumber int
	Model      StepModel
	ToolCall   ToolCall
	Messages   []provider.Message
	DurationMs int64
	Success    bool
	Output     json.RawMessage
	Error      error
}

// StopConditionState is passed to stop condition functions.
type StopConditionState struct {
	Steps []StepResult
}

// StopCondition is a function that determines whether the step loop should stop.
type StopCondition func(state StopConditionState) bool

// StepCountIs returns a StopCondition that stops after n steps.
func StepCountIs(n int) StopCondition {
	return func(state StopConditionState) bool {
		return len(state.Steps) >= n
	}
}

// HasToolCall returns a StopCondition that stops when the most recent step
// called any of the named tools. Calls in earlier steps do not count, and with
// no names it never stops.
func HasToolCall(toolNames ...string) StopCondition {
	return func(state StopConditionState) bool {
		if len(state.Steps) == 0 {
			return false
		}
		last := state.Steps[len(state.Steps)-1]
		for _, tc := range last.ToolCalls {
			if slices.Contains(toolNames, tc.ToolName) {
				return true
			}
		}
		return false
	}
}

// PrepareStepState is passed to the PrepareStep callback.
// StepNumber is the zero-based index of the step being prepared, equal to len(Steps).
type PrepareStepState struct {
	Steps      []StepResult
	StepNumber int
	Model      provider.LanguageModel
	// Messages contains the provider messages for the current step. PrepareStep
	// message overrides carry forward to later steps.
	Messages []provider.Message
	// InitialMessages contains the original input messages before configured
	// system messages and approval-generated tool results are added.
	InitialMessages []provider.Message
	// ResponseMessages contains response messages accumulated before the current
	// step, including approval-generated tool results from the initial input.
	ResponseMessages []provider.Message
	// Context contains the effective runtime context for the current step.
	Context any
}

// PrepareStepFunc is a callback that customizes each step before the provider call.
type PrepareStepFunc func(PrepareStepState) (*PrepareStepResult, error)

// PrepareStepResult contains per-step overrides from PrepareStep.
type PrepareStepResult struct {
	Model            provider.LanguageModel
	System           []SystemModelMessage
	ToolChoice       *provider.ToolChoice
	ActiveTools      []string
	Messages         []provider.Message
	ProviderOptions  provider.ProviderOptions
	Context          any
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	Reasoning        *provider.ReasoningEffort
}
