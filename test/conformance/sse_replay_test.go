//go:build conformance

package conformance

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRawSSEReplay(t *testing.T) {
	first := "\ufeff: ping\r\nevent: original\r\ndata:{\r\ndata:\"type\":\"different\",\"n\":9007199254740993}\r\n\r\n"
	last := "data: [DONE]\n\n"
	for _, tc := range []struct {
		name   string
		inputs []string
		wire   []string
	}{
		{"single", []string{"input.sse"}, []string{first + last}},
		{"numbered", []string{"input-1.sse", "input-2.sse"}, []string{first, last}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for i, name := range tc.inputs {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(tc.wire[i]), 0o600))
			}
			names, err := replayInputFiles(dir, OperationStream)
			require.NoError(t, err)
			require.Equal(t, tc.inputs, names)
			replay, err := NewReplayServer(dir, "openai-compatible")
			require.NoError(t, err)
			t.Cleanup(replay.Close)
			for _, want := range tc.wire {
				response, err := replay.Server.Client().Post(replay.Server.URL, "application/json", strings.NewReader("{}"))
				require.NoError(t, err)
				body, err := io.ReadAll(response.Body)
				require.NoError(t, response.Body.Close())
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, response.StatusCode)
				require.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))
				require.Equal(t, want, string(body))
			}
			require.Equal(t, len(names), replay.RequestCount())
		})
	}

	for _, names := range [][]string{
		{"input.sse", "input.chunks.txt"},
		{"input-1.sse", "input-3.sse"},
		{"input.sse", "input.response.json"},
	} {
		t.Run(strings.Join(names, "+"), func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range names {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
			}
			_, err := replayInputFiles(dir, OperationStream)
			require.Error(t, err)
		})
	}
}
