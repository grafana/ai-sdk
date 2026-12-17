//go:build !conformance_legacy

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObserveResponsesTermination_ImportedQuota(t *testing.T) {
	input, err := os.ReadFile(filepath.Join("..", "..", "..", "test", "conformance", "openai", "upstream", "error", "input.chunks.txt"))
	require.NoError(t, err)
	var sse strings.Builder
	for _, line := range bytes.Split(bytes.TrimSpace(input), []byte{'\n'}) {
		var event struct {
			Type string `json:"type"`
		}
		require.NoError(t, json.Unmarshal(line, &event))
		sse.WriteString("event: " + event.Type + "\ndata: " + string(line) + "\n\n")
	}
	wire := sse.String()
	prefix, _, found := strings.Cut(wire, "event: response.failed\n")
	require.True(t, found)
	for _, tc := range []struct {
		name string
		wire string
		hold bool
	}{
		{"all frames available", wire, false},
		{"tail not yet delivered", prefix, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/v1/responses", r.URL.Path)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.wire)
				if tc.hold {
					assert.NoError(t, http.NewResponseController(w).Flush())
					<-r.Context().Done()
				}
			}))
			t.Cleanup(server.Close)
			t.Cleanup(server.CloseClientConnections)
			client := openai.NewClient(option.WithBaseURL(server.URL+"/v1/"), option.WithAPIKey("synthetic-key"), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			capture, err := observeResponsesTermination(ctx, cancel, client, json.RawMessage(`{"stream":true}`), "observe")
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, capture.Status)
			assert.Equal(t, tc.wire, capture.Wire)
			if tc.hold {
				assert.Equal(t, "unread", capture.WireEnd)
			}
			assert.Equal(t, responsesSDKOutcome{Kind: responsesSDKStreamError, Code: "insufficient_quota"}, capture.SDK)
			assert.Nil(t, capture.SDKTerminal)
			require.Len(t, capture.Events, 2)
			assert.Contains(t, string(capture.Events[0]), `"type":"response.created"`)
			assert.Contains(t, string(capture.Events[1]), `"type":"response.in_progress"`)
		})
	}
}
