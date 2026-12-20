package aisdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/provider"
)

func TestStreamText_PartialReasoningInResults(t *testing.T) {
	metadata := provider.ProviderMetadata{"anthropic": json.RawMessage(`{"signature":"sig"}`)}
	deltas := []provider.StreamPart{
		{Type: provider.PartReasoningStart, ID: "r1"},
		{Type: provider.PartReasoningDelta, ID: "r1", Delta: "think "},
		{Type: provider.PartReasoningDelta, ID: "r1", Delta: "more", ProviderMetadata: metadata},
	}

	for _, tc := range []struct {
		name string
		tail []provider.StreamPart
	}{
		{name: "interrupted finish", tail: []provider.StreamPart{{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonInterrupted}}}},
		{name: "stream closes without finish"},
		{name: "stream error", tail: []provider.StreamPart{{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "boom"})}}},
		{name: "closed block", tail: []provider.StreamPart{
			{Type: provider.PartReasoningEnd, ID: "r1"},
			{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := append(append([]provider.StreamPart{}, deltas...), tc.tail...)
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: projectionParts(parts...)}, nil
			}}

			result := StreamText(context.Background(), model, WithModelMessages(provider.UserText("go")))
			var text string
			var ends int
			for chunk := range result.ToUIMessageStream() {
				switch chunk.Type {
				case ChunkReasoningDelta:
					text += chunk.Delta
				case ChunkReasoningEnd:
					ends++
				}
			}
			result.Wait()

			assert.Equal(t, "think more", text)
			wantEnds := 0
			if tc.name == "closed block" {
				wantEnds = 1
			}
			assert.Equal(t, wantEnds, ends, "no reasoning end should be fabricated")

			want := []ReasoningOutput{ReasoningTextOutput{Text: "think more", ProviderMetadata: metadata}}
			assert.Equal(t, want, result.Reasoning())
			steps := result.Steps()
			require.Len(t, steps, 1)
			assert.Equal(t, want, steps[0].Reasoning)
			assert.Equal(t, "think more", steps[0].ReasoningText)
		})
	}

	t.Run("caller cancels", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			ch := make(chan provider.StreamPart)
			go func() {
				defer close(ch)
				for _, part := range deltas {
					select {
					case ch <- part:
					case <-ctx.Done():
						return
					}
				}
				<-ctx.Done()
			}()
			return &provider.StreamResult{Stream: ch}, nil
		}}

		result := StreamText(ctx, model, WithModelMessages(provider.UserText("go")))
		var seen int
		for part := range result.FullStream() {
			if _, ok := part.(StreamReasoningDelta); ok {
				if seen++; seen == 2 {
					cancel()
				}
			}
		}
		result.Wait()

		// A step canceled mid-stream is not recorded, so nothing is exposed.
		assert.Empty(t, result.Steps())
		assert.Empty(t, result.Reasoning())
	})
}
