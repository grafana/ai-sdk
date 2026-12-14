package aisdk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSmoothStream(t *testing.T) {
	text := func(id, value string) StreamTextDelta { return StreamTextDelta{ID: id, Text: value} }
	metadata := provider.ProviderMetadata{"test": json.RawMessage(`{"flag":true}`)}
	metadataDelta := StreamTextDelta{ID: "1", Text: "partial", ProviderMetadata: metadata}
	emptyMetadataDelta := StreamReasoningDelta{ID: "2", ProviderMetadata: metadata}
	for _, tc := range []struct {
		name     string
		detector ChunkDetector
		input    []TextStreamPart
		want     []TextStreamPart
	}{
		{
			name: "word and whitespace", input: []TextStreamPart{text("1", " He"), text("1", "llo\u00a0world "), text("1", "again"), StreamTextEnd{ID: "1"}},
			want: []TextStreamPart{text("1", " Hello\u00a0"), text("1", "world "), text("1", "again"), StreamTextEnd{ID: "1"}},
		},
		{
			name: "ping does not flush", input: []TextStreamPart{StreamTextStart{ID: "1"}, text("1", "Hel"), StreamPing{}, text("1", "lo "), StreamTextEnd{ID: "1"}},
			want: []TextStreamPart{StreamTextStart{ID: "1"}, StreamPing{}, text("1", "Hello "), StreamTextEnd{ID: "1"}},
		},
		{
			name: "line", detector: SmoothStreamLineChunks,
			input: []TextStreamPart{text("1", "first"), text("1", " line\n\nsecond"), text("1", " line\nthird")},
			want:  []TextStreamPart{text("1", "first line\n\n"), text("1", "second line\n"), text("1", "third")},
		},
		{
			name: "custom", detector: func(s string) (string, bool) {
				i := strings.IndexByte(s, '.')
				return s[:i+1], i >= 0
			},
			input: []TextStreamPart{text("1", "a.b"), text("1", ".c")},
			want:  []TextStreamPart{text("1", "a."), text("1", "b."), text("1", "c")},
		},
		{
			name: "ID, metadata and kind boundaries", input: []TextStreamPart{text("0", "zero"), text("1", "one"), metadataDelta,
				StreamReasoningDelta{ID: "2", Text: "thinking"}, emptyMetadataDelta},
			want: []TextStreamPart{text("0", "zero"), text("1", "one"), metadataDelta, StreamReasoningDelta{ID: "2", Text: "thinking"}, emptyMetadataDelta},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			factory := SmoothStream(WithSmoothStreamDelay(0), WithSmoothStreamChunkDetector(tc.detector))
			for range 2 {
				transform := factory(StreamTextTransformOptions{})
				var got []TextStreamPart
				emit := func(part TextStreamPart) { got = append(got, part) }
				for _, part := range tc.input {
					require.NoError(t, transform.Transform(t.Context(), part, emit))
				}
				require.NoError(t, transform.Flush(t.Context(), emit))
				assert.Equal(t, tc.want, got)
			}
		})
	}
}

func TestSmoothStream_InvalidDetectorAndCancellation(t *testing.T) {
	for _, invalid := range []string{"", "not a prefix"} {
		transform := SmoothStream(WithSmoothStreamDelay(0), WithSmoothStreamChunkDetector(func(string) (string, bool) {
			return invalid, true
		}))(StreamTextTransformOptions{})
		err := transform.Transform(t.Context(), StreamTextDelta{Text: "hello "}, func(TextStreamPart) {})
		assert.ErrorContains(t, err, "nonempty prefix")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transform := SmoothStream(WithSmoothStreamDelay(time.Hour))(StreamTextTransformOptions{})
	var chunks []TextStreamPart
	err := transform.Transform(ctx, StreamTextDelta{Text: "hello world "}, func(part TextStreamPart) {
		chunks = append(chunks, part)
		cancel()
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []TextStreamPart{StreamTextDelta{Text: "hello "}}, chunks)
}
