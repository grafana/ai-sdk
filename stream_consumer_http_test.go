package aisdk

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateUIMessageStreamWithContext_HTTPDisconnect(t *testing.T) {
	finished := make(chan UIMessageStreamOnFinishState, 1)
	exited := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream := CreateUIMessageStreamWithContext(r.Context(), CreateUIMessageStreamParams{
			Execute: func(writer *UIMessageStreamWriter) error {
				defer close(exited)
				if err := writer.Write(StartChunk("http-message")); err != nil {
					return err
				}
				<-writer.Context().Done()
				return writer.Context().Err()
			},
			OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
		})
		_ = PipeUIMessageStreamToResponse(w, stream)
	}))
	defer server.Close()
	response, err := server.Client().Get(server.URL)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	require.NoError(t, err)
	assert.Contains(t, line, "http-message")
	require.NoError(t, response.Body.Close())
	state := awaitUICancellationValue(t, finished)
	assert.True(t, state.IsCancelled)
	assert.False(t, state.IsAborted)
	awaitUICancellationValue(t, exited)
}

func TestCreateUIMessageStreamWithContext_HTTPWriteFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan UIMessageStreamOnFinishState, 1)
	resume := make(chan struct{})
	stream := CreateUIMessageStreamWithContext(ctx, CreateUIMessageStreamParams{
		Execute: func(writer *UIMessageStreamWriter) error {
			if err := writer.Write(StartChunk("write-failure")); err != nil {
				return err
			}
			<-resume
			return nil
		},
		OnFinish: func(s UIMessageStreamOnFinishState) { finished <- s },
	})
	require.Error(t, PipeUIMessageStreamToResponse(failingWriter{httptest.NewRecorder()}, stream))
	close(resume)
	state := awaitUICancellationValue(t, finished)
	assert.False(t, state.IsCancelled)
	assert.False(t, state.IsAborted)
}
