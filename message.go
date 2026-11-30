package aisdk

import (
	"encoding/json"

	"github.com/grafana/ai-sdk/provider"
)

// Role is an alias for provider.Role, used on UIMessage.
// UIMessages use system, user, and assistant roles.
type Role = provider.Role

// Role constants re-exported from the provider package.
const (
	RoleSystem    = provider.RoleSystem
	RoleUser      = provider.RoleUser
	RoleAssistant = provider.RoleAssistant
)

// UIMessage is the canonical message type for the AI SDK UI protocol.
// It is JSON-serializable for persistence and wire transfer.
type UIMessage struct {
	ID       string          `json:"id"`
	Role     Role            `json:"role"`
	Parts    []Part          `json:"parts"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

// Part is the interface for all UIMessage part types.
// Consumers type-switch on concrete types: TextPart, ReasoningPart,
// ToolInvocationPart, DynamicToolUIPart, FilePart, ReasoningFilePart,
// SourceURLPart, SourceDocumentPart, DataPart, CustomPart, StepStartPart.
type Part interface {
	PartType() string
}

// UIPartType identifies the wire type of a UIMessage part.
type UIPartType string

const (
	UIPartText           UIPartType = "text"
	UIPartReasoning      UIPartType = "reasoning"
	UIPartToolInvocation UIPartType = "tool-invocation"
	UIPartDynamicTool    UIPartType = "dynamic-tool"
	UIPartFile           UIPartType = "file"
	UIPartReasoningFile  UIPartType = "reasoning-file"
	UIPartSourceURL      UIPartType = "source-url"
	UIPartSourceDocument UIPartType = "source-document"
	UIPartData           UIPartType = "data"
	UIPartCustom         UIPartType = "custom"
	UIPartStepStart      UIPartType = "step-start"
)

// TextPart carries text content in a UIMessage.
type TextPart struct {
	Citations        []provider.Citation       `json:"citations,omitzero"`
	Text             string                    `json:"text"`
	State            string                    `json:"state,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

// PartType implements Part.
func (TextPart) PartType() string { return string(UIPartText) }

// ReasoningPart carries model reasoning in a UIMessage.
type ReasoningPart struct {
	ID               string                    `json:"id,omitempty"`
	Text             string                    `json:"text"`
	State            string                    `json:"state,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

// PartType implements Part.
func (ReasoningPart) PartType() string { return string(UIPartReasoning) }

// ToolApproval carries approval status for a tool invocation. Mirrors the
// upstream `approval` object on `ToolUIPart` (see Vercel AI SDK
// `ui-messages.ts`), where ID identifies the approval request and Approved
// is unset while a request is pending and set true/false once the user
// responds.
type ToolApproval struct {
	ID       string `json:"id,omitempty"`
	Approved *bool  `json:"approved,omitempty"`
	// Descriptor retains opaque approval request data, including JSON null.
	Descriptor json.RawMessage `json:"descriptor,omitempty"`
	// RequestReason explains the request; nil is absent and an empty string is present.
	RequestReason *string `json:"requestReason,omitempty"`
	// Reason explains the decision; nil differs from an explicitly empty reason.
	Reason      *string `json:"reason,omitempty"`
	IsAutomatic bool    `json:"isAutomatic,omitempty"`
	Signature   string  `json:"signature,omitempty"`
}

// ToolInvocationState identifies the lifecycle state of a tool invocation.
type ToolInvocationState string

const (
	ToolStateInputStreaming    ToolInvocationState = "input-streaming"
	ToolStateInputAvailable    ToolInvocationState = "input-available"
	ToolStateApprovalRequested ToolInvocationState = "approval-requested"
	ToolStateApprovalResponded ToolInvocationState = "approval-responded"
	ToolStateOutputAvailable   ToolInvocationState = "output-available"
	ToolStateOutputError       ToolInvocationState = "output-error"
	ToolStateOutputDenied      ToolInvocationState = "output-denied"
)

// ToolInvocationPart carries a tool invocation lifecycle in a UIMessage.
// Title, ErrorText and Preliminary use nil for absence and preserve explicit
// empty strings or false. Output-error requires a non-nil ErrorText.
// ToolMetadata and call/result metadata preserve non-nil empty objects.
// RawInput stores accumulated input-streaming text as a JSON string and retains
// legacy output-error input separately from Input. Other opaque JSON fields
// preserve JSON null, while nil means absent.
type ToolInvocationPart struct {
	toolUnavailable        bool
	InputEncoding          provider.ToolInputEncoding `json:"inputEncoding,omitempty"`
	ToolCallID             string                     `json:"toolCallId"`
	ToolName               string                     `json:"toolName"`
	State                  ToolInvocationState        `json:"state"`
	Title                  *string                    `json:"title,omitempty"`
	ToolMetadata           map[string]json.RawMessage `json:"toolMetadata,omitempty"`
	Input                  json.RawMessage            `json:"input,omitempty"`
	RawInput               json.RawMessage            `json:"rawInput,omitempty"`
	Output                 json.RawMessage            `json:"output,omitempty"`
	ErrorText              *string                    `json:"errorText,omitempty"`
	Preliminary            *bool                      `json:"preliminary,omitempty"`
	ProviderExecuted       bool                       `json:"providerExecuted,omitempty"`
	Approval               *ToolApproval              `json:"approval,omitempty"`
	CallProviderMetadata   provider.ProviderMetadata  `json:"callProviderMetadata,omitzero"`
	ResultProviderMetadata provider.ProviderMetadata  `json:"resultProviderMetadata,omitzero"`
}

// PartType implements Part.
func (p ToolInvocationPart) PartType() string { return "tool-" + p.ToolName }

// DynamicToolUIPart carries a dynamic/MCP tool invocation in a UIMessage.
// Same shape and field-presence contracts as [ToolInvocationPart], but with
// type "dynamic-tool" on the wire. Parts normalized from a static tool whose
// definition is unavailable or incompatible persist "dynamic": false, so model
// conversion keeps omitting their output while the tool remains unavailable.
type DynamicToolUIPart struct {
	toolUnavailable        bool
	InputEncoding          provider.ToolInputEncoding `json:"inputEncoding,omitempty"`
	ToolCallID             string                     `json:"toolCallId"`
	ToolName               string                     `json:"toolName"`
	State                  ToolInvocationState        `json:"state"`
	Title                  *string                    `json:"title,omitempty"`
	ToolMetadata           map[string]json.RawMessage `json:"toolMetadata,omitempty"`
	Input                  json.RawMessage            `json:"input,omitempty"`
	RawInput               json.RawMessage            `json:"rawInput,omitempty"`
	Output                 json.RawMessage            `json:"output,omitempty"`
	ErrorText              *string                    `json:"errorText,omitempty"`
	Preliminary            *bool                      `json:"preliminary,omitempty"`
	ProviderExecuted       bool                       `json:"providerExecuted,omitempty"`
	Approval               *ToolApproval              `json:"approval,omitempty"`
	CallProviderMetadata   provider.ProviderMetadata  `json:"callProviderMetadata,omitzero"`
	ResultProviderMetadata provider.ProviderMetadata  `json:"resultProviderMetadata,omitzero"`
}

// PartType implements Part.
func (DynamicToolUIPart) PartType() string { return string(UIPartDynamicTool) }

// FilePart carries file data in a UIMessage. ProviderReference maps provider
// names to provider-specific file IDs and, when present, takes precedence over
// URL during conversion to model messages.
type FilePart struct {
	MediaType         string                    `json:"mediaType"`
	URL               string                    `json:"url"`
	Filename          *string                   `json:"filename,omitempty"`
	ProviderReference map[string]string         `json:"providerReference,omitempty"`
	ProviderMetadata  provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

type filePartFields FilePart

type filePartWire struct {
	filePartFields
	Type              string            `json:"type,omitempty"`
	ProviderReference map[string]string `json:"providerReference,omitzero"`
}

func (p FilePart) wire(typeName string) filePartWire {
	return filePartWire{filePartFields(p), typeName, p.ProviderReference}
}

func (p FilePart) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.wire(""))
}

// PartType implements Part.
func (FilePart) PartType() string { return string(UIPartFile) }

func optionalInputFilename(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func inputFilenameValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ReasoningFilePart carries a file generated as part of model reasoning.
type ReasoningFilePart struct {
	MediaType        string                    `json:"mediaType"`
	URL              string                    `json:"url"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

// PartType implements Part.
func (ReasoningFilePart) PartType() string { return string(UIPartReasoningFile) }

// SourceURLPart carries a URL source reference in a UIMessage.
type SourceURLPart struct {
	SourceID         string                    `json:"sourceId"`
	URL              string                    `json:"url"`
	Title            string                    `json:"title,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

// PartType implements Part.
func (SourceURLPart) PartType() string { return string(UIPartSourceURL) }

// SourceDocumentPart carries a document source reference in a UIMessage.
type SourceDocumentPart struct {
	SourceID         string                    `json:"sourceId"`
	MediaType        string                    `json:"mediaType"`
	Title            string                    `json:"title"`
	Filename         string                    `json:"filename,omitempty"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitzero"`
}

// PartType implements Part.
func (SourceDocumentPart) PartType() string { return string(UIPartSourceDocument) }

// DataPart carries custom data in a UIMessage.
// On the wire, it serializes as type "data-{DataName}".
type DataPart struct {
	DataName string          `json:"dataName"`
	ID       string          `json:"id,omitempty"`
	Data     json.RawMessage `json:"data"`
}

// PartType implements Part.
func (p DataPart) PartType() string { return "data-" + p.DataName }

// CustomPart carries provider-specific custom content in a UIMessage.
type CustomPart struct {
	Kind             string                    `json:"kind"`
	ProviderMetadata provider.ProviderMetadata `json:"providerMetadata,omitempty"`
}

// PartType implements Part.
func (CustomPart) PartType() string { return string(UIPartCustom) }

// StepStartPart marks the beginning of a new step in a UIMessage.
type StepStartPart struct{}

// PartType implements Part.
func (StepStartPart) PartType() string { return string(UIPartStepStart) }
