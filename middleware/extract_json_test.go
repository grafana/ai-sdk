package middleware

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractJSON_Generate(t *testing.T) {
	model := &mockModel{
		doGenerate: func(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
			return &provider.GenerateResult{
				Content: []provider.GenerateContentPart{
					{Type: provider.ContentText, Text: "```json\n{\"ok\":true}\n```"},
					{Type: provider.ContentReasoning, Text: "kept"},
				},
			}, nil
		},
	}
	wrapped := WrapLanguageModel(model, ExtractJSON(ExtractJSONOptions{}))

	got, err := wrapped.DoGenerate(context.Background(), provider.CallOptions{})
	require.NoError(t, err)
	require.Len(t, got.Content, 2)
	assert.Equal(t, `{"ok":true}`, got.Content[0].Text)
	assert.Equal(t, provider.ContentReasoning, got.Content[1].Type)
}

func TestExtractJSON_Stream(t *testing.T) {
	model := &mockModel{
		doStream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			ch := make(chan provider.StreamPart, 5)
			ch <- provider.StreamPart{Type: provider.PartTextStart, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "```json\n"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "{\"ok\":true}\n```"}
			ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartFinish}
			close(ch)
			return &provider.StreamResult{Stream: ch}, nil
		},
	}
	wrapped := WrapLanguageModel(model, ExtractJSON(ExtractJSONOptions{}))

	result, err := wrapped.DoStream(context.Background(), provider.CallOptions{})
	require.NoError(t, err)
	var parts []provider.StreamPart
	for part := range result.Stream {
		parts = append(parts, part)
	}
	require.GreaterOrEqual(t, len(parts), 4)
	assert.Equal(t, provider.PartTextStart, parts[0].Type)
	var text strings.Builder
	for _, part := range parts[1 : len(parts)-2] {
		assert.Equal(t, provider.PartTextDelta, part.Type)
		text.WriteString(part.Delta)
	}
	assert.Equal(t, `{"ok":true}`, text.String())
	assert.Equal(t, provider.PartTextEnd, parts[len(parts)-2].Type)
	assert.Equal(t, provider.PartFinish, parts[len(parts)-1].Type)
}

func TestExtractJSON_StreamSuffix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delta []string
		want  string
	}{
		{
			name:  "long split closing fence tail",
			delta: []string{"```\n{}\n", "`", "``", strings.Repeat(" ", 32), "\t\r\n", "\u00a0\ufeff"},
			want:  `{}`,
		},
		{
			name:  "confirmed internal whitespace and backticks",
			delta: []string{"```json\n" + `{"tick":"left`, "   ``", "`   ", `right"}`, "\n```"},
			want:  "{\"tick\":\"left   ```   right\"}",
		},
		{
			name:  "trailing incomplete fence is content",
			delta: []string{"text\n", "``", strings.Repeat(" ", 32)},
			want:  "text\n``",
		},
		{
			name:  "only the last three adjacent backticks are stripped",
			delta: []string{"text\n", "``", "``", "\r\n"},
			want:  "text\n`",
		},
		{
			name:  "unicode scalar at the old byte cut",
			delta: []string{`{"text":"😀0123456789`, `"}`},
			want:  `{"text":"😀0123456789"}`,
		},
		{
			name:  "next line is not ECMAScript whitespace",
			delta: []string{"text\n```", "\u0085", " "},
			want:  "text\n```\u0085",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockModel{
				doStream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					ch := make(chan provider.StreamPart, len(tc.delta)+3)
					ch <- provider.StreamPart{Type: provider.PartTextStart, ID: "t1"}
					for _, delta := range tc.delta {
						ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: delta}
					}
					ch <- provider.StreamPart{Type: provider.PartReasoningStart, ID: "r1"}
					ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: "t1"}
					close(ch)
					return &provider.StreamResult{Stream: ch}, nil
				},
			}
			wrapped := WrapLanguageModel(model, ExtractJSON(ExtractJSONOptions{}))
			result, err := wrapped.DoStream(context.Background(), provider.CallOptions{})
			require.NoError(t, err)
			var text strings.Builder
			for part := range result.Stream {
				switch part.Type {
				case provider.PartTextDelta:
					assert.True(t, utf8.ValidString(part.Delta), "invalid UTF-8 delta: %q", part.Delta)
					wire, err := json.Marshal(part)
					require.NoError(t, err)
					var decoded provider.StreamPart
					require.NoError(t, json.Unmarshal(wire, &decoded))
					text.WriteString(decoded.Delta)
				case provider.PartReasoningStart:
					assert.NotEmpty(t, text.String(), "confirmed text should be streamed before text-end")
				}
			}
			assert.Equal(t, tc.want, text.String())
		})
	}
}

func TestExtractJSON_StreamPreservesLeadingWhitespaceInFinalSuffix(t *testing.T) {
	model := &mockModel{
		doStream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			ch := make(chan provider.StreamPart, 5)
			ch <- provider.StreamPart{Type: provider.PartTextStart, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "```json\n"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "{\"ok\":   true}\n```"}
			ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartFinish}
			close(ch)
			return &provider.StreamResult{Stream: ch}, nil
		},
	}
	wrapped := WrapLanguageModel(model, ExtractJSON(ExtractJSONOptions{}))

	result, err := wrapped.DoStream(context.Background(), provider.CallOptions{})
	require.NoError(t, err)
	var text strings.Builder
	for part := range result.Stream {
		if part.Type == provider.PartTextDelta {
			text.WriteString(part.Delta)
		}
	}
	assert.Equal(t, `{"ok":   true}`, text.String())
}

func TestExtractJSON_StreamCustomTransformBuffersUntilEnd(t *testing.T) {
	model := &mockModel{
		doStream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			ch := make(chan provider.StreamPart, 5)
			ch <- provider.StreamPart{Type: provider.PartTextStart, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "abc"}
			ch <- provider.StreamPart{Type: provider.PartTextDelta, ID: "t1", Delta: "def"}
			ch <- provider.StreamPart{Type: provider.PartTextEnd, ID: "t1"}
			ch <- provider.StreamPart{Type: provider.PartFinish}
			close(ch)
			return &provider.StreamResult{Stream: ch}, nil
		},
	}
	var inputs []string
	wrapped := WrapLanguageModel(model, ExtractJSON(ExtractJSONOptions{
		Transform: func(text string) string {
			inputs = append(inputs, text)
			return strings.ToUpper(text)
		},
	}))

	result, err := wrapped.DoStream(context.Background(), provider.CallOptions{})
	require.NoError(t, err)
	var parts []provider.StreamPart
	for part := range result.Stream {
		parts = append(parts, part)
	}
	require.Len(t, parts, 4)
	assert.Equal(t, []string{"abcdef"}, inputs)
	assert.Equal(t, provider.PartTextStart, parts[0].Type)
	assert.Equal(t, "ABCDEF", parts[1].Delta)
	assert.Equal(t, provider.PartTextEnd, parts[2].Type)
	assert.Equal(t, provider.PartFinish, parts[3].Type)
}
