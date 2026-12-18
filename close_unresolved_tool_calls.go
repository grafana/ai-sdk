package aisdk

import (
	"slices"

	"github.com/grafana/ai-sdk/provider"
)

// CloseUnresolvedToolCalls returns a copy of messages in which every local
// tool call without a result gets an error result whose text is text. Use it
// before a caller continues from a step whose finish reason withheld tool
// execution, such as [provider.FinishReasonLength]: that step can keep a
// complete call without a result, and the next model call then fails with
// [MissingToolResultsError].
//
// A call counts as resolved when a tool result for it follows before the next
// user or system message, as prompt validation requires. Provider-executed
// calls and calls with a tool approval request are left to their own
// orchestration. A new result joins the tool message that directly follows
// the call's assistant message, or a new tool message there.
//
// The function does not modify messages. Upstream has no equivalent helper.
func CloseUnresolvedToolCalls(messages []provider.Message, text string) []provider.Message {
	result := make([]provider.Message, 0, len(messages)+1)
	var pending []provider.ContentPart
	for i, message := range messages {
		if len(pending) > 0 {
			message.Content = slices.Concat(message.Content, pending)
			pending = nil
		}
		result = append(result, message)
		if message.Role != provider.RoleAssistant {
			continue
		}
		var closing []provider.ContentPart
		for _, part := range message.Content {
			if part.Type == provider.ContentPartTypeToolCall && !part.ProviderExecuted && !toolCallSettled(messages[i:], part.ToolCallID) {
				closing = append(closing, provider.ToolResultPart(part.ToolCallID, part.ToolName,
					&provider.ToolResultOutput{Type: provider.ToolOutputErrorText, Text: text}))
			}
		}
		switch {
		case len(closing) == 0:
		case i+1 < len(messages) && messages[i+1].Role == provider.RoleTool:
			pending = closing
		default:
			result = append(result, provider.NewToolMessage(closing...))
		}
	}
	return result
}

// toolCallSettled reports whether the call has a tool result or an approval
// request in messages, which start at the call's assistant message, before
// the next user or system message.
func toolCallSettled(messages []provider.Message, toolCallID string) bool {
	for i, message := range messages {
		switch message.Role {
		case provider.RoleUser, provider.RoleSystem:
			if i > 0 {
				return false
			}
		case provider.RoleAssistant:
			if slices.ContainsFunc(message.Content, func(part provider.ContentPart) bool {
				return part.Type == provider.ContentPartTypeToolApprovalRequest && part.ToolCallID == toolCallID
			}) {
				return true
			}
		case provider.RoleTool:
			if slices.ContainsFunc(message.Content, func(part provider.ContentPart) bool {
				return part.Type == provider.ContentPartTypeToolResult && part.ToolCallID == toolCallID
			}) {
				return true
			}
		}
	}
	return false
}
