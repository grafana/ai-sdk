package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObserveChatAbort(t *testing.T) {
	const route = "/apis/test/v1/chat/completions"
	t.Run("observes actual disconnect before forwarding cancellation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		forwarded := make(chan context.Context, 1)
		notified := make(chan struct{})
		release := make(chan struct{})
		allowResponse := sync.OnceFunc(func() { close(release) })
		observer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			close(notified)
			<-release
			w.WriteHeader(http.StatusNoContent)
		}))
		defer observer.Close()
		handler, err := observeChatAbort(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			forwarded <- r.Context()
			_, err := io.WriteString(w, "hello\n")
			assert.NoError(t, err)
			assert.NoError(t, http.NewResponseController(w).Flush())
			<-r.Context().Done()
		}), observer.URL)
		require.NoError(t, err)
		ingress := httptest.NewServer(handler)
		defer ingress.Close()
		defer allowResponse()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingress.URL+route, nil)
		require.NoError(t, err)
		resp, err := ingress.Client().Do(req)
		require.NoError(t, err)
		defer func() { assert.NoError(t, resp.Body.Close()) }()
		first := make([]byte, len("hello\n"))
		_, err = io.ReadFull(resp.Body, first)
		require.NoError(t, err)
		require.Equal(t, "hello\n", string(first))
		forward := <-forwarded
		select {
		case <-notified:
			t.Fatal("abort observer called before the HTTP client disconnected")
		default:
		}
		cancel()
		select {
		case <-notified:
			require.NoError(t, forward.Err(), "the native side must still be live while ingress abort is recorded")
		case <-time.After(time.Second):
			t.Fatal("HTTP disconnect was not observed")
		}
		allowResponse()
		select {
		case <-forward.Done():
			assert.ErrorIs(t, context.Cause(forward), context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("observed abort was not propagated")
		}
	})
	t.Run("normal HTTP completion does not record an abort", func(t *testing.T) {
		observer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("normal EOF is not a downstream abort")
			w.WriteHeader(http.StatusNoContent)
		}))
		defer observer.Close()
		handler, err := observeChatAbort(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}), observer.URL)
		require.NoError(t, err)
		server := httptest.NewServer(handler)
		defer server.Close()
		resp, err := server.Client().Post(server.URL+route, "", nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	})
}
