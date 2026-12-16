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
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/responses", r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse.String())
	}))
	t.Cleanup(server.Close)
	client := openai.NewClient(option.WithBaseURL(server.URL+"/v1/"), option.WithAPIKey("synthetic-key"), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	capture, err := observeResponsesTermination(ctx, cancel, client, json.RawMessage(`{"stream":true}`), "observe")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, capture.Status)
	assert.Equal(t, sse.String(), capture.Wire)
	assert.Equal(t, responsesSDKOutcome{Kind: responsesSDKStreamError, Code: "insufficient_quota"}, capture.SDK)
	require.Len(t, capture.Events, 2)
	assert.Contains(t, string(capture.Events[0]), `"type":"response.created"`)
	assert.Contains(t, string(capture.Events[1]), `"type":"response.in_progress"`)
}
