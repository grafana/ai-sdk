package middleware

import (
	"context"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMiddleware_StructuredOutputSelection(t *testing.T) {
	for _, tc := range []struct {
		name        string
		middleware  Middleware
		input, want string
		content     string
		wantParts   int
	}{
		{"JSON fences", ExtractJSON(ExtractJSONOptions{}), "```json\n{\"ok\":true}\n```", `{"ok":true}`, "```json\n{}\n```", 1},
		{"custom JSON transform", ExtractJSON(ExtractJSONOptions{Transform: strings.ToUpper}), "answer", "ANSWER", "draft", 1},
		{"reasoning", ExtractReasoning(ExtractReasoningOptions{TagName: "think"}), "<think>private</think>{}", "{}", "<think>draft</think>answer", 2},
		{"reasoning separator", ExtractReasoning(ExtractReasoningOptions{TagName: "think", Separator: "|"}), "a<think>b</think>c<think>d</think>e", "a|c|e", "draft", 1},
		{"start with reasoning", ExtractReasoning(ExtractReasoningOptions{TagName: "think", StartWithReasoning: true}), "private</think>{}", "{}", "draft", 1},
		{"unmatched reasoning", ExtractReasoning(ExtractReasoningOptions{TagName: "think", StartWithReasoning: true}), "unchanged", "unchanged", "draft", 1},
		{"passthrough", Middleware{}, "answer", "answer", "draft", 1},
	} {
		for _, presence := range []string{"present", "empty", "absent"} {
			t.Run(tc.name+"/"+presence, func(t *testing.T) {
				var selected *string
				want := (*string)(nil)
				if presence == "present" {
					selected = new(tc.input)
					want = new(tc.want)
				}
				if presence == "empty" {
					selected = new("")
					want = new("")
				}
				result := &provider.GenerateResult{StructuredOutputText: selected, Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: tc.content}}}
				model := &mockModel{doGenerate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) { return result, nil }}
				got, err := WrapLanguageModel(model, tc.middleware).DoGenerate(t.Context(), provider.CallOptions{})
				require.NoError(t, err)
				assert.Equal(t, want, got.StructuredOutputText)
				assert.Len(t, got.Content, tc.wantParts)
			})
		}
	}
}
