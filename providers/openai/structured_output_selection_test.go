package openai

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertResponse_StructuredOutputSelection(t *testing.T) {
	message := func(id, phase string, parts ...map[string]any) map[string]any {
		if parts == nil {
			parts = []map[string]any{}
		}
		return map[string]any{"id": id, "type": "message", "role": "assistant", "status": "completed", "phase": phase, "content": parts}
	}
	text := func(s string) map[string]any {
		return map[string]any{"type": "output_text", "text": s, "annotations": []any{}}
	}
	annotated := text(`{"ok":true}`)
	annotated["annotations"] = []any{map[string]any{"type": "url_citation", "url": "https://example.com", "title": "Reference", "start_index": 0, "end_index": 2}}
	draft := message("draft", "commentary", text("draft"))
	first := message("first", "final_answer", text(`{"first":true}`))
	for _, tc := range []struct {
		name   string
		output []map[string]any
		want   *string
	}{
		{"last final", []map[string]any{draft, first, message("last", "final_answer", text(`{"ok":true}`))}, new(`{"ok":true}`)},
		{"joined parts", []map[string]any{draft, message("last", "final_answer", text(`{"ok":`), text(`true}`))}, new(`{"ok":true}`)},
		{"empty text", []map[string]any{first, message("last", "final_answer", text(""))}, new("")},
		{"no parts", []map[string]any{first, message("last", "final_answer")}, new("")},
		{"incomplete JSON", []map[string]any{first, message("last", "final_answer", text(`{"ok":`))}, new(`{"ok":`)},
		{"refusal", []map[string]any{first, message("last", "final_answer", text("Sorry: "), map[string]any{"type": "refusal", "refusal": "cannot comply"})}, new("Sorry: cannot comply")},
		{"no final", []map[string]any{draft}, nil},
		{"no phase", []map[string]any{message("unphased", "", text(`{"ok":true}`))}, nil},
		{"no messages", []map[string]any{}, nil},
		{"annotations", []map[string]any{draft, message("final", "final_answer", annotated)}, new(`{"ok":true}`)},
		{"later commentary", []map[string]any{first, draft}, new(`{"first":true}`)},
	} {
		for _, format := range []struct {
			name       string
			value      *provider.ResponseFormat
			selectText bool
		}{
			{"json", &provider.ResponseFormat{Type: provider.ResponseFormatJSON}, true},
			{"schema", &provider.ResponseFormat{Type: provider.ResponseFormatJSON, Schema: json.RawMessage(`{"type":"object"}`)}, true},
			{"text", &provider.ResponseFormat{Type: provider.ResponseFormatText}, false},
			{"absent", nil, false},
		} {
			t.Run(tc.name+"/"+format.name, func(t *testing.T) {
				body, err := json.Marshal(map[string]any{"id": "response", "model": "gpt-5.3-codex", "output": tc.output, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}})
				require.NoError(t, err)
				response := decodeResponse(t, string(body))
				_, _, br, err := buildParams("gpt-5.3-codex", provider.CallOptions{ResponseFormat: format.value})
				require.NoError(t, err)
				got := mustConvertResponse(t, response, br)
				baseline := mustConvertResponse(t, response, buildResult{})
				assert.Equal(t, baseline.Content, got.Content)
				assert.Equal(t, baseline.Usage, got.Usage)
				assert.Equal(t, baseline.ProviderMetadata, got.ProviderMetadata)
				assert.Equal(t, baseline.FinishReason, got.FinishReason)
				assert.Equal(t, baseline.Response, got.Response)
				if format.selectText {
					assert.Equal(t, tc.want, got.StructuredOutputText)
				} else {
					assert.Nil(t, got.StructuredOutputText)
				}
			})
		}
	}
}
