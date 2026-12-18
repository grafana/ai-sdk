package aisdk

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamText_Ping(t *testing.T) {
	t.Run("bypasses withheld tool input", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			parts := make(chan provider.StreamPart, 2)
			parts <- provider.StreamPart{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup"}
			parts <- provider.StreamPart{Type: provider.PartPing}
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: parts}, nil
			}}
			var chunks []TextStreamPart
			result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
				WithToolChoice(provider.ToolChoice{Type: provider.ToolChoiceNone}),
				OnChunk(func(event OnChunkState) { chunks = append(chunks, event.Chunk) }),
			)
			stream := result.FullStream()
			defer close(parts)
			synctest.Wait()
			assert.Equal(t, []TextStreamPart{StreamPing{}}, chunks)
			assert.IsType(t, StreamStart{}, <-stream)
			assert.IsType(t, StreamStartStep{}, <-stream)
			select {
			case part := <-stream:
				assert.Equal(t, StreamPing{}, part)
			default:
				t.Error("ping did not reach FullStream while the provider was waiting")
			}
		})
	})

	t.Run("without generated output", func(t *testing.T) {
		result := StreamText(t.Context(), effectiveToolChoiceModel([]provider.StreamPart{{Type: provider.PartPing}}),
			WithModelMessages(provider.UserText("test")),
		)
		parts := collectLifecycleParts(result)
		assert.Contains(t, parts, StreamPing{})
		assert.ErrorIs(t, result.Err(), ErrNoOutputGenerated)

		uiResult := StreamText(t.Context(), effectiveToolChoiceModel([]provider.StreamPart{{Type: provider.PartPing}}),
			WithModelMessages(provider.UserText("test")),
		)
		var types []ChunkType
		for chunk := range uiResult.ToUIMessageStream() {
			types = append(types, chunk.Type)
		}
		assert.Equal(t, []ChunkType{ChunkStart, ChunkStartStep, ChunkError}, types)
	})

	t.Run("does not resolve a pending error", func(t *testing.T) {
		failure := provider.NewAPICallError(provider.APICallErrorOptions{Message: "observed error"})
		for _, tc := range []struct {
			name   string
			finish *provider.StreamPart
		}{
			{name: "EOF"},
			{name: "recovery", finish: &provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				parts := []provider.StreamPart{
					{Type: provider.PartError, APICallError: failure},
					{Type: provider.PartPing},
				}
				if tc.finish != nil {
					parts = append(parts, *tc.finish)
				}
				result := StreamText(t.Context(), streamErrorModel(parts...), WithModelMessages(provider.UserText("test")))
				var observed []TextStreamPart
				for part := range result.FullStream() {
					switch part.(type) {
					case StreamError, StreamPing:
						observed = append(observed, part)
					}
				}
				assert.Equal(t, []TextStreamPart{StreamError{Error: failure}, StreamPing{}}, observed)
				if tc.finish == nil {
					assert.ErrorIs(t, result.Err(), failure)
				} else {
					assert.NoError(t, result.Err())
				}
			})
		}
	})

	for _, tc := range []struct {
		name   string
		config TimeoutConfig
		prefix []provider.StreamPart
	}{
		{name: "first chunk deadline", config: TimeoutConfig{FirstChunk: time.Second}},
		{name: "chunk deadline", config: TimeoutConfig{Chunk: time.Second}, prefix: []provider.StreamPart{
			{Type: provider.PartTextStart, ID: "text"},
			{Type: provider.PartTextDelta, ID: "text", Delta: "ready"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parts := make(chan provider.StreamPart, 4)
				for _, part := range tc.prefix {
					parts <- part
				}
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: parts}, nil
				}}
				var pings int
				result := StreamText(t.Context(), model, WithModelMessages(provider.UserText("test")),
					WithTimeout(tc.config), OnChunk(func(event OnChunkState) {
						if _, ok := event.Chunk.(StreamPing); ok {
							pings++
						}
					}),
				)
				defer close(parts)
				synctest.Wait()
				for range 3 {
					time.Sleep(250 * time.Millisecond)
					parts <- provider.StreamPart{Type: provider.PartPing}
					synctest.Wait()
				}
				require.Equal(t, 3, pings)
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				select {
				case <-result.done:
					assert.ErrorIs(t, result.abortError(), context.Canceled)
				default:
					t.Error("pings extended the output deadline")
				}
			})
		})
	}
}
