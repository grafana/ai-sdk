package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunChatProtocol_PartialEvidence(t *testing.T) {
	t.Run("continuation without a tool retains its first turn", func(t *testing.T) {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"response","model":"native","object":"chat.completion","created":1,"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"no tool"}}]}`)
		}))
		t.Cleanup(host.Close)
		result, err := runChatProtocol(t.Context(), input{BaseURL: host.URL + "/v1/", Token: "synthetic", Model: "chat", Prompt: "hello", Scenario: chatToolContinuationScenario})
		require.NoError(t, err)
		require.Len(t, result.Turns, 1)
		assert.Equal(t, "no tool", result.Turns[0].Text)
		assert.False(t, result.Completed)
		assert.Contains(t, result.Error, "expected one SDK tool call")
	})

	t.Run("empty-choice chunk without usage is observable", func(t *testing.T) {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"response\",\"choices\":[],\"usage\":{\"total_tokens\":5}}\n\n"+
				"data: {\"id\":\"response\",\"choices\":[]}\n\ndata: [DONE]\n\n")
		}))
		t.Cleanup(host.Close)
		result, err := runChatProtocol(t.Context(), input{BaseURL: host.URL + "/v1/", Token: "synthetic", Model: "chat", Prompt: "hello", Scenario: chatToolStreamScenario})
		require.NoError(t, err)
		require.Len(t, result.Turns, 1)
		assert.Empty(t, result.Turns[0].Error)
		assert.Equal(t, []int64{5}, result.Turns[0].Usage)
		require.NotNil(t, result.Turns[0].LastEmptyChoiceUsage)
		assert.Zero(t, *result.Turns[0].LastEmptyChoiceUsage)
	})
}
