package openaicompatible

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/require"
)

type closeCountingBody struct {
	io.ReadCloser
	calls *atomic.Int32
}

func (b closeCountingBody) Close() error {
	b.calls.Add(1)
	return b.ReadCloser.Close()
}

func TestDoStream_SSEEventLimit(t *testing.T) {
	const defaultLimitMiB = 64
	const ready = `data: {"choices":[{"delta":{"content":"ready"}}]}` + "\n\n"
	const finish = `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
	padding := strings.Repeat(" ", 1<<20)
	for _, tc := range []struct {
		name        string
		write       func(io.Writer)
		wantText    string
		wantFailure bool
		wantToolEnd bool
	}{
		{
			name: "total size can exceed the event limit",
			write: func(w io.Writer) {
				frame := `data: {"choices":[{"delta":{"content":"x"}}]}` + padding + "\n\n"
				for range defaultLimitMiB + 1 {
					if _, err := io.WriteString(w, frame); err != nil {
						return
					}
				}
				_, _ = io.WriteString(w, finish)
			},
			wantText: "ready" + strings.Repeat("x", defaultLimitMiB+1),
		},
		{
			name: "complete multiline event exceeds the limit",
			write: func(w io.Writer) {
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"lookup","arguments":""}}]}}]}`+"\n\n")
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"oversized"}}]}`+"\n")
				line := "data: " + padding + "\n"
				for range defaultLimitMiB {
					if _, err := io.WriteString(w, line); err != nil {
						return
					}
				}
				_, _ = io.WriteString(w, "\n"+ready+finish)
			},
			wantText: "ready", wantFailure: true, wantToolEnd: true,
		},
		{
			name: "unterminated line exceeds the limit",
			write: func(w io.Writer) {
				_, _ = io.WriteString(w, "data: x")
				for range defaultLimitMiB {
					if _, err := io.WriteString(w, padding); err != nil {
						return
					}
				}
			},
			wantText: "ready", wantFailure: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, ready)
				tc.write(w)
			}))
			defer server.Close()

			var closes atomic.Int32
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				res, err := server.Client().Transport.RoundTrip(req)
				if err == nil {
					res.Body = closeCountingBody{ReadCloser: res.Body, calls: &closes}
				}
				return res, err
			})}
			result, err := New("test", WithBaseURL(server.URL), WithHTTPClient(client)).DoStream(t.Context(), provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hi")},
			})
			require.NoError(t, err)
			parts := collectStreamParts(result)
			require.Equal(t, int32(1), closes.Load())
			var gotText strings.Builder
			var failures []provider.StreamPart
			var toolInputParts []provider.StreamPartType
			for _, part := range parts {
				switch part.Type {
				case provider.PartTextDelta:
					gotText.WriteString(part.Delta)
				case provider.PartError:
					failures = append(failures, part)
				case provider.PartToolInputStart, provider.PartToolInputEnd:
					require.Equal(t, "t1", part.ID)
					toolInputParts = append(toolInputParts, part.Type)
				case provider.PartToolCall:
					t.Fatal("stream finalized an unfinished tool call")
				}
			}
			if tc.wantToolEnd {
				require.Equal(t, []provider.StreamPartType{provider.PartToolInputStart, provider.PartToolInputEnd}, toolInputParts)
			} else {
				require.Empty(t, toolInputParts)
			}
			require.NotEmpty(t, parts)
			last := parts[len(parts)-1]
			require.Equal(t, provider.PartFinish, last.Type)
			require.NotNil(t, last.FinishReason)
			if tc.wantFailure {
				require.Len(t, failures, 1)
				require.Equal(t, provider.StreamFatalFailure, failures[0].Disposition)
				apiErr := failures[0].APICallError
				require.ErrorIs(t, apiErr, sse.ErrEventTooLarge)
				require.False(t, apiErr.IsRetryable)
				require.Equal(t, &provider.StreamErrorDetails{Origin: provider.StreamErrorDecode}, apiErr.Stream)
				require.Empty(t, apiErr.ResponseBody)
				require.Equal(t, provider.FinishReasonError, last.FinishReason.Unified)
			} else {
				require.Empty(t, failures)
				require.Equal(t, provider.FinishReasonStop, last.FinishReason.Unified)
			}
			require.Equal(t, tc.wantText, gotText.String())
		})
	}
}

func TestDoStream_CancelDuringIncompleteSSE(t *testing.T) {
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"ready"}}]}` +
			"\r\rdata: unfinished"))
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var closes atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		res, err := server.Client().Transport.RoundTrip(req)
		if err == nil {
			res.Body = closeCountingBody{ReadCloser: res.Body, calls: &closes}
		}
		return res, err
	})}
	result, err := New("test", WithBaseURL(server.URL), WithHTTPClient(client)).DoStream(ctx, provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hi")},
	})
	require.NoError(t, err)
	for {
		select {
		case part, open := <-result.Stream:
			require.True(t, open)
			if part.Type != provider.PartTextDelta {
				continue
			}
			require.Equal(t, "ready", part.Delta)
		case <-ctx.Done():
			t.Fatal("no subscribed text before the upstream stream ended")
		}
		break
	}
	cancel()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case part, open := <-result.Stream:
			if !open {
				require.Equal(t, int32(1), closes.Load())
				select {
				case <-stopped:
				case <-timeout:
					t.Fatal("upstream response stayed open after cancellation")
				}
				return
			}
			if part.Type == provider.PartFinish {
				require.NotEqual(t, provider.FinishReasonStop, part.FinishReason.Unified)
			}
		case <-timeout:
			t.Fatal("provider stream stayed open after cancellation")
		}
	}
}
