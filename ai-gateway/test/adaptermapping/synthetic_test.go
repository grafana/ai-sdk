package adaptermapping

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/require"
)

const (
	privateErrorText = "synthetic private upstream error"
	privateErrorBody = "synthetic-private-error-body"
)

func TestAdapterMapping_SyntheticTerminations(t *testing.T) {
	for _, tc := range []struct {
		name          string
		finish        provider.FinishReason
		status        int
		truncatedTool bool
	}{
		{name: "stop", finish: provider.FinishReason{Unified: provider.FinishReasonStop}},
		{name: "stop-sequence", finish: provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "stop_sequence"}},
		{name: "pause-turn", finish: provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "pause_turn"}},
		{name: "tool-calls", finish: provider.FinishReason{Unified: provider.FinishReasonToolCalls}},
		{name: "length", finish: provider.FinishReason{Unified: provider.FinishReasonLength}},
		{name: "length-with-truncated-tool", finish: provider.FinishReason{Unified: provider.FinishReasonLength}, truncatedTool: true},
		{name: "content-filter", finish: provider.FinishReason{Unified: provider.FinishReasonContentFilter}},
		{name: "error-finish", finish: provider.FinishReason{Unified: provider.FinishReasonError}},
		{name: "interrupted", finish: provider.FinishReason{Unified: provider.FinishReasonInterrupted}},
		{name: "other", finish: provider.FinishReason{Unified: provider.FinishReasonOther}},
		{name: "dependency-failed-after-text", status: 400},
		{name: "rate-limit-after-text", status: 429},
		{name: "overload-after-text", status: 529},
		{name: "timeout-after-text", status: 504},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.StreamPart{
				{Type: provider.PartStreamStart},
				{Type: provider.PartTextStart, ID: "text"},
				{Type: provider.PartTextDelta, ID: "text", Delta: "Synthetic text."},
				{Type: provider.PartTextEnd, ID: "text"},
			}
			if tc.status != 0 {
				parts = append(parts, provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: tc.status, Message: privateErrorText, ResponseBody: privateErrorBody})})
			} else {
				if tc.truncatedTool {
					parts = append(parts, provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "tool", ToolName: "lookup", Input: `{"city":`})
				} else if tc.finish.Unified == provider.FinishReasonToolCalls {
					parts = append(parts, provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "tool", ToolName: "lookup", Input: `{"city":"Paris"}`})
				}
				parts = append(parts, provider.StreamPart{Type: provider.PartFinish, FinishReason: &tc.finish, Usage: &provider.Usage{
					InputTokens:  provider.InputTokenUsage{Total: new(10), NoCache: new(5), CacheRead: new(3), CacheWrite: new(2)},
					OutputTokens: provider.OutputTokenUsage{Total: new(5), Text: new(5)},
				}})
			}
			g := golden{parts: parts}
			for _, p := range parts {
				raw, err := json.Marshal(p)
				require.NoError(t, err)
				g.raw = append(g.raw, raw)
			}
			apis := adapters
			if tc.truncatedTool {
				apis = slices.DeleteFunc(slices.Clone(apis), func(a adapter) bool { return a.name != "chat" && a.name != "responses" })
			}
			replayAdapters(t, g, apis)
		})
	}
}
