package execution

import (
	"context"

	"github.com/grafana/ai-sdk/provider"
)

type toolPhase uint8

const (
	toolInputOpen toolPhase = iota + 1
	toolInputClosed
	toolCallEmitted
	toolResultPreliminary
	toolResultEmitted
	toolInputAbandoned
)

type streamTool struct {
	reemitted        bool
	providerExecuted bool
	approvalID       string
	name             string
	phase            toolPhase
}

// StreamValidator checks the output lifecycle of one stream, part by part. It
// is not safe for concurrent use, and each stream needs its own.
//
// A stream is a sequence of response segments. A segment opens at the start
// of the stream and at every response-metadata part, and a finish ends it.
// Response metadata and finish require no pending tool result previews,
// including for calls in the prompt's [ToolHistory]. They also require all
// text, reasoning and tool input blocks to be closed unless configured with
// [WithInterruptedBlocks]; a text block retired under [WithSupersededText]
// is not required to be, since it is no longer active. After a finish, only
// response metadata, raw and error parts may follow.
//
// The other rules are: a stream-start only as the first part; text that never
// reuses an ID within its segment and never overlaps, unless the call opts into
// [WithSupersededText]; reasoning blocks that may run concurrently but never
// reuse an ID within their segment; the tool input, call, preview, result and
// approval phases, with tool and approval IDs unique within the stream; and a
// finish with no warnings, a finish reason, usage and a registered unified
// finish reason. Error and raw parts change no lifecycle state other than the
// start position.
type StreamValidator struct {
	allowInterruptedBlocks bool
	allowSupersededText    bool
	started                bool
	segmentFinished        bool
	abandonedOpenBlocks    bool
	trailingError          bool
	activeText             string
	textIDs                map[string]struct{}
	reasoning              map[string]struct{}
	reasoningIDs           map[string]struct{}
	tools                  map[string]streamTool
	history                map[string]streamTool
	approvalIDs            map[string]struct{}
}

type streamPolicy struct {
	allowInterruptedBlocks bool
	allowSupersededText    bool
}

type streamPolicyKey struct{}

// StreamOption configures stream output validation for a call.
type StreamOption func(*streamPolicy)

// WithInterruptedBlocks lets a valid interrupted finish abandon open text,
// reasoning and tool input without releasing any tool IDs.
func WithInterruptedBlocks() StreamOption {
	return func(policy *streamPolicy) { policy.allowInterruptedBlocks = true }
}

// WithSupersededText lets a text start with an unused ID retire the text block
// still open, without synthesizing its end. The retired ID stays reserved for
// the segment and accepts no further delta or end, and the newest block must
// still end before a finish or response metadata.
func WithSupersededText() StreamOption {
	return func(policy *streamPolicy) { policy.allowSupersededText = true }
}

func withStreamOptions(ctx context.Context, options ...StreamOption) context.Context {
	var policy streamPolicy
	for _, option := range options {
		option(&policy)
	}
	return context.WithValue(ctx, streamPolicyKey{}, policy)
}

// NewStreamValidator uses the call's output policy and its own copy of history.
func NewStreamValidator(ctx context.Context, history ToolHistory) *StreamValidator {
	policy, _ := ctx.Value(streamPolicyKey{}).(streamPolicy)
	validator := &StreamValidator{
		allowInterruptedBlocks: policy.allowInterruptedBlocks,
		allowSupersededText:    policy.allowSupersededText,
		textIDs:                make(map[string]struct{}),
		reasoning:              make(map[string]struct{}),
		reasoningIDs:           make(map[string]struct{}),
		tools:                  make(map[string]streamTool),
		history:                make(map[string]streamTool, len(history)),
		approvalIDs:            make(map[string]struct{}),
	}
	for id, name := range history {
		validator.history[id] = streamTool{name: name, phase: toolCallEmitted, providerExecuted: true}
	}
	return validator
}

// Check validates the next part and, when it is valid, records it. It returns
// [ErrInvalidOutput] for a part that breaks a rule.
func (v *StreamValidator) Check(part provider.StreamPart) error {
	v.abandonedOpenBlocks = false
	if !v.check(part) {
		return ErrInvalidOutput
	}
	v.started = true
	switch part.Type {
	case provider.PartError:
		v.trailingError = true
	case provider.PartRaw:
	default:
		v.trailingError = false
	}
	return nil
}

// SegmentFinished reports whether the last lifecycle part accepted was a
// finish, so that a provider close now ends the stream cleanly. Raw and error
// parts are not lifecycle parts.
func (v *StreamValidator) SegmentFinished() bool { return v.segmentFinished }

// TrailingError reports whether an error part was accepted after the last
// lifecycle part, so that a provider close now ends the stream after an error
// the stream already carries.
func (v *StreamValidator) TrailingError() bool { return v.trailingError }

func (v *StreamValidator) check(part provider.StreamPart) bool {
	if v.segmentFinished && !allowedAfterFinish(part.Type) {
		return false
	}
	switch part.Type {
	case provider.PartStreamStart:
		return !v.started
	case provider.PartResponseMeta:
		if !v.canEndSegment(false) {
			return false
		}
		v.startSegment()
	case provider.PartTextStart:
		if _, used := v.textIDs[part.ID]; used || (v.activeText != "" && !v.allowSupersededText) || part.ID == "" {
			return false
		}
		v.textIDs[part.ID] = struct{}{}
		v.activeText = part.ID
	case provider.PartTextDelta, provider.PartTextEnd:
		if v.activeText == "" || part.ID != v.activeText {
			return false
		}
		if part.Type == provider.PartTextEnd {
			v.activeText = ""
		}
	case provider.PartReasoningStart:
		if _, used := v.reasoningIDs[part.ID]; used || part.ID == "" {
			return false
		}
		v.reasoningIDs[part.ID] = struct{}{}
		v.reasoning[part.ID] = struct{}{}
	case provider.PartReasoningDelta, provider.PartReasoningEnd:
		if _, active := v.reasoning[part.ID]; !active {
			return false
		}
		if part.Type == provider.PartReasoningEnd {
			delete(v.reasoning, part.ID)
		}
	case provider.PartReasoningFile, provider.PartFile, provider.PartSource, provider.PartCustom, provider.PartError, provider.PartRaw:
	case provider.PartToolInputStart, provider.PartToolInputDelta, provider.PartToolInputEnd, provider.PartToolCall, provider.PartToolResult:
		return v.checkTool(part)
	case provider.PartToolApprovalRequest:
		return v.checkApproval(part)
	case provider.PartFinish:
		if len(part.Warnings) != 0 || part.FinishReason == nil || part.Usage == nil || !registeredFinishReason(part.FinishReason.Unified) {
			return false
		}
		abandon := v.allowInterruptedBlocks && part.FinishReason.Unified == provider.FinishReasonInterrupted
		if !v.canEndSegment(abandon) {
			return false
		}
		if abandon {
			v.abandonOpenBlocks()
		}
		v.segmentFinished = true
	default:
		return false
	}
	return true
}

func allowedAfterFinish(partType provider.StreamPartType) bool {
	switch partType {
	case provider.PartResponseMeta, provider.PartRaw, provider.PartError:
		return true
	default:
		return false
	}
}

func (v *StreamValidator) canEndSegment(allowOpenBlocks bool) bool {
	if !allowOpenBlocks && (v.activeText != "" || len(v.reasoning) != 0) {
		return false
	}
	for _, tool := range v.tools {
		if tool.phase == toolResultPreliminary || (!allowOpenBlocks && tool.phase == toolInputOpen) {
			return false
		}
	}
	for _, tool := range v.history {
		if tool.phase == toolResultPreliminary {
			return false
		}
	}
	return true
}

func (v *StreamValidator) abandonOpenBlocks() {
	v.abandonedOpenBlocks = v.activeText != "" || len(v.reasoning) != 0
	v.activeText = ""
	clear(v.reasoning)
	for id, tool := range v.tools {
		if tool.phase == toolInputOpen {
			v.abandonedOpenBlocks = true
			tool.phase = toolInputAbandoned
			v.tools[id] = tool
		}
	}
}

func (v *StreamValidator) startSegment() {
	v.segmentFinished = false
	clear(v.textIDs)
	clear(v.reasoningIDs)
}

func (v *StreamValidator) checkTool(part provider.StreamPart) bool {
	id := part.ID
	if part.Type == provider.PartToolCall || part.Type == provider.PartToolResult {
		id = part.ToolCallID
	}
	if id == "" {
		return false
	}
	current, exists := v.tools[id]
	_, seenInHistory := v.history[id]
	historical := false
	if !exists && (part.Type == provider.PartToolResult || part.Type == provider.PartToolCall) {
		current, historical = v.history[id]
		exists = historical
	}
	next := current
	switch part.Type {
	case provider.PartToolInputStart:
		if exists || seenInHistory || part.ToolName == "" || isTrue(part.Preliminary) {
			return false
		}
		next = streamTool{name: part.ToolName, phase: toolInputOpen, providerExecuted: part.ProviderExecuted}
	case provider.PartToolInputDelta, provider.PartToolInputEnd:
		if !exists || current.phase != toolInputOpen || part.ProviderExecuted || isTrue(part.Dynamic) || isTrue(part.Preliminary) {
			return false
		}
		if part.Type == provider.PartToolInputEnd {
			next.phase = toolInputClosed
		}
	case provider.PartToolCall:
		if part.ToolName == "" || isTrue(part.Preliminary) {
			return false
		}
		if historical && (!part.ProviderExecuted || current.phase != toolCallEmitted || current.reemitted || current.name != part.ToolName) {
			return false
		}
		if !historical && exists && (current.phase != toolInputClosed || current.name != part.ToolName) {
			return false
		}
		next = streamTool{name: part.ToolName, phase: toolCallEmitted, providerExecuted: part.ProviderExecuted, reemitted: historical, approvalID: current.approvalID}
	case provider.PartToolResult:
		if !exists || part.ToolName == "" || (current.phase != toolCallEmitted && current.phase != toolResultPreliminary) || current.name != part.ToolName || !validToolResult(part.Result) {
			return false
		}
		next.phase = toolResultEmitted
		if isTrue(part.Preliminary) {
			next.phase = toolResultPreliminary
		}
	}
	if historical {
		v.history[id] = next
	} else {
		v.tools[id] = next
	}
	return true
}

func (v *StreamValidator) checkApproval(part provider.StreamPart) bool {
	current, exists := v.tools[part.ToolCallID]
	historical := false
	if !exists {
		current, exists = v.history[part.ToolCallID]
		historical = exists
	}
	if !exists || !current.providerExecuted || current.phase != toolCallEmitted || current.approvalID != "" || part.ApprovalID == "" || part.ProviderExecuted || part.Dynamic != nil || part.Preliminary != nil {
		return false
	}
	if _, used := v.approvalIDs[part.ApprovalID]; used {
		return false
	}
	v.approvalIDs[part.ApprovalID] = struct{}{}
	current.approvalID = part.ApprovalID
	if historical {
		v.history[part.ToolCallID] = current
	} else {
		v.tools[part.ToolCallID] = current
	}
	return true
}
