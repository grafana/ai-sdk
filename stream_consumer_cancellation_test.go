package aisdk

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func awaitUICancellationValue[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancellation cleanup")
		var zero T
		return zero
	}
}

func TestCreateUIMessageStreamWithContext_Cancellation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		terminal      *UIMessageChunk
		cancelled     bool
		aborted       bool
		assemblyError bool
	}{
		{name: "partial", cancelled: true},
		{name: "abort", terminal: &UIMessageChunk{Type: ChunkAbort}, aborted: true},
		{name: "finish chunk before producer completes", terminal: &UIMessageChunk{Type: ChunkFinish, FinishReason: "stop"}, cancelled: true},
		{name: "error chunk without producer failure", terminal: &UIMessageChunk{Type: ChunkError, ErrorText: "failed"}, cancelled: true},
		{name: "assembly failure", terminal: &UIMessageChunk{Type: ChunkTextDelta, ID: "missing", Delta: "invalid"}, assemblyError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan UIMessageStreamOnFinishState, 2)
			exited := make(chan error, 1)
			var calls atomic.Int32
			stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
				GenerateID: func() string { return "message" },
				Execute: func(w *UIMessageStreamWriter) error {
					for _, chunk := range []UIMessageChunk{{Type: ChunkStart}, {Type: ChunkTextStart, ID: "text"}, {Type: ChunkTextDelta, ID: "text", Delta: "Hello"}} {
						if err := w.Write(chunk); err != nil {
							return err
						}
					}
					if tc.terminal != nil {
						if err := w.Write(*tc.terminal); err != nil {
							return err
						}
					}
					<-w.Context().Done()
					err := w.Write(UIMessageChunk{Type: ChunkTextDelta, ID: "text", Delta: "late"})
					exited <- err
					return err
				},
				OnFinish: func(state UIMessageStreamOnFinishState) { calls.Add(1); finished <- state },
			})
			count := 3
			if tc.terminal != nil {
				count++
			}
			for range count {
				awaitUICancellationValue(t, stream)
			}
			cancel()
			state := awaitUICancellationValue(t, finished)
			require.ErrorIs(t, awaitUICancellationValue(t, exited), context.Canceled)
			assert.Equal(t, tc.cancelled, state.IsCancelled)
			assert.Equal(t, tc.aborted, state.IsAborted)
			assert.Equal(t, tc.assemblyError, state.AssemblyError != nil)
			assert.Equal(t, "message", state.ResponseMessage.ID)
			require.Len(t, state.ResponseMessage.Parts, 1)
			switch part := state.ResponseMessage.Parts[0].(type) {
			case TextPart:
				assert.Equal(t, "Hello", part.Text)
			default:
				t.Fatalf("expected text part, got %T", part)
			}
			for chunk := range stream {
				assert.NotEqual(t, ChunkError, chunk.Type)
			}
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestCreateUIMessageStreamWithContext_BlockedOperations(t *testing.T) {
	for _, operation := range []string{"write", "merge"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := make(chan struct{})
			exited := make(chan error, 1)
			finished := make(chan UIMessageStreamOnFinishState, 1)
			stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
				Execute: func(w *UIMessageStreamWriter) error {
					if operation == "merge" {
						close(ready)
						source := make(chan UIMessageChunk)
						go func() { <-w.Context().Done(); close(source) }()
						err := w.Merge(source)
						exited <- err
						return err
					}
					for i := 0; ; i++ {
						if i == defaultWriterBuffer*2 {
							close(ready)
						}
						if err := w.Write(UIMessageChunk{Type: ChunkStart}); err != nil {
							exited <- err
							return err
						}
					}
				},
				OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
			})
			awaitUICancellationValue(t, ready)
			cancel()
			assert.True(t, awaitUICancellationValue(t, finished).IsCancelled)
			require.ErrorIs(t, awaitUICancellationValue(t, exited), context.Canceled)
			for range stream {
			}
		})
	}
}

func TestCreateUIMessageStreamWithContext_Completed(t *testing.T) {
	for _, executeErr := range []error{nil, errors.New("producer failure")} {
		t.Run("completion", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan UIMessageStreamOnFinishState, 2)
			writerContext := make(chan context.Context, 1)
			stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
				Execute:  func(w *UIMessageStreamWriter) error { writerContext <- w.Context(); return executeErr },
				OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
			})
			for range stream {
			}
			state := awaitUICancellationValue(t, finished)
			cancel()
			assert.False(t, state.IsCancelled)
			assert.False(t, state.IsAborted)
			assert.ErrorIs(t, awaitUICancellationValue(t, writerContext).Err(), context.Canceled)
			assert.Empty(t, finished)
		})
	}
}

func TestCreateUIMessageStreamWithContext_PreCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	finished := make(chan UIMessageStreamOnFinishState, 1)
	var executed atomic.Bool
	stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
		Execute:  func(*UIMessageStreamWriter) error { executed.Store(true); return nil },
		OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
	})
	for range stream {
	}
	assert.True(t, awaitUICancellationValue(t, finished).IsCancelled)
	assert.False(t, executed.Load())
}

func TestCreateUIMessageStreamWithContext_ClosedWriterDoesNotBlockCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closed := make(chan struct{})
	exited := make(chan struct{})
	finished := make(chan UIMessageStreamOnFinishState, 1)
	stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
		Execute: func(w *UIMessageStreamWriter) error {
			if err := w.Close(); err != nil {
				return err
			}
			close(closed)
			<-w.Context().Done()
			close(exited)
			return nil
		},
		OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
	})
	awaitUICancellationValue(t, closed)
	cancel()
	assert.True(t, awaitUICancellationValue(t, finished).IsCancelled)
	awaitUICancellationValue(t, exited)
	for range stream {
	}
}

func TestCreateUIMessageStreamWithContext_PublishedFailurePrecedesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writerCh := make(chan *UIMessageStreamWriter, 1)
	stepReached := make(chan struct{})
	resume := make(chan struct{})
	finished := make(chan UIMessageStreamOnFinishState, 1)
	stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
		Execute: func(w *UIMessageStreamWriter) error {
			writerCh <- w
			if err := w.Write(UIMessageChunk{Type: ChunkFinishStep}); err != nil {
				return err
			}
			return errors.New("producer failure")
		},
		OnStepEnd: func(UIMessageStreamOnStepEndState) { close(stepReached); <-resume },
		OnFinish:  func(s UIMessageStreamOnFinishState) { finished <- s },
	})
	writer := awaitUICancellationValue(t, writerCh)
	awaitUICancellationValue(t, stepReached)
	require.Eventually(t, func() bool {
		writer.mu.Lock()
		defer writer.mu.Unlock()
		return writer.closed
	}, 5*time.Second, time.Millisecond)
	cancel()
	close(resume)
	state := awaitUICancellationValue(t, finished)
	assert.False(t, state.IsCancelled)
	assert.False(t, state.IsAborted)
	for range stream {
	}
}

func TestCreateUIMessageStreamWithContext_MergedModelCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	producerExited := make(chan struct{})
	executeExited := make(chan struct{})
	finished := make(chan UIMessageStreamOnFinishState, 1)
	model := &mockModel{streamFunc: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		parts := make(chan provider.StreamPart)
		go func() {
			defer close(parts)
			defer close(producerExited)
			for _, part := range []provider.StreamPart{
				{Type: provider.PartStreamStart},
				{Type: provider.PartTextStart, ID: "text"},
				{Type: provider.PartTextDelta, ID: "text", Delta: "partial"},
			} {
				select {
				case parts <- part:
				case <-ctx.Done():
					return
				}
			}
			<-ctx.Done()
		}()
		return &provider.StreamResult{Stream: parts}, nil
	}}
	stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
		Execute: func(w *UIMessageStreamWriter) error {
			defer close(executeExited)
			result := StreamText(w.Context(), model)
			source := result.ToUIMessageStream()
			err := w.Merge(source)
			if err != nil {
				for range source {
				}
			}
			result.Wait()
			return err
		},
		OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
	})
	for chunk := range stream {
		if chunk.Type == ChunkTextDelta {
			cancel()
			break
		}
	}
	assert.True(t, awaitUICancellationValue(t, finished).IsCancelled)
	awaitUICancellationValue(t, producerExited)
	awaitUICancellationValue(t, executeExited)
	for range stream {
	}
}
