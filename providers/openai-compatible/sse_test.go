package openaicompatible

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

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
