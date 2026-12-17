package adaptermapping

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkChat(t *testing.T, server *httptest.Server, g golden, _ <-chan provider.CallOptions) {
	t.Helper()
	plan := expectedNative(t, "chat", g)
	body := nativeRequest(t, g, map[string]any{
		"messages": []map[string]string{{"role": "user", "content": prompt}},
		"stream":   true, "stream_options": map[string]bool{"include_usage": true},
	}, func(name string) any {
		return map[string]any{"type": "function", "function": map[string]any{"name": name, "parameters": json.RawMessage(objectSchema)}}
	})
	httpClient, captured := captureClient(server)
	client := openai.NewClient(option.WithAPIKey("test"), option.WithBaseURL(server.URL+"/v1/"), option.WithHTTPClient(httpClient), option.WithMaxRetries(0))
	stream := client.Chat.Completions.NewStreaming(t.Context(), openai.ChatCompletionNewParams{}, option.WithRequestBody("application/json", body))
	defer func() { _ = stream.Close() }()

	var chunks int
	var id, reason string
	var usage *openai.CompletionUsage
	var text []string
	var tools []callValue
	for stream.Next() {
		chunk := stream.Current()
		chunks++
		assert.Equal(t, "chat.completion.chunk", string(chunk.Object))
		if chunks == 1 {
			id = chunk.ID
			assert.NotEmpty(t, id)
		}
		assert.Equal(t, id, chunk.ID)
		for key := range chunk.JSON.ExtraFields {
			assert.Equal(t, "grafana", key)
		}
		if len(chunk.Choices) == 0 {
			assert.NotEmpty(t, reason, "usage must follow the finish")
			assert.Nil(t, usage, "duplicate usage chunk")
			if chunk.JSON.Usage.Valid() {
				usage = &chunk.Usage
			}
			continue
		}
		assert.Empty(t, reason, "choice after finish")
		assert.False(t, chunk.JSON.Usage.Valid(), "usage must be in a usage-only chunk")
		require.Len(t, chunk.Choices, 1)
		choice := chunk.Choices[0]
		assert.Zero(t, choice.Index)
		assert.Empty(t, choice.Delta.JSON.ExtraFields)
		assert.Empty(t, choice.Delta.Refusal)
		if chunks == 1 {
			assert.Equal(t, "assistant", choice.Delta.Role)
		}
		if choice.Delta.Content != "" {
			text = append(text, choice.Delta.Content)
		}
		for _, delta := range choice.Delta.ToolCalls {
			if delta.ID != "" {
				require.Equal(t, len(tools), int(delta.Index))
				assert.Equal(t, "function", string(delta.Type))
				tools = append(tools, callValue{ID: delta.ID, Name: delta.Function.Name})
			} else {
				assert.Empty(t, delta.Function.Name, "function name must be sent once")
			}
			require.True(t, delta.Index >= 0 && int(delta.Index) < len(tools))
			tools[delta.Index].Arguments += delta.Function.Arguments
		}
		reason = choice.FinishReason
	}
	if g.setup != nil {
		require.Error(t, stream.Err())
		assert.Equal(t, rateLimited.http, captured.status)
		checkErrorFrame(t, string(captured.body), rateLimited.chat, "")
		return
	}
	require.Equal(t, 200, captured.status)
	frames := sseData(t, captured.body)
	require.NotEmpty(t, frames)
	last := frames[len(frames)-1]
	assert.Equal(t, len(frames)-1, chunks, "SDK must read the full event sequence")
	assert.Equal(t, plan.textDeltas, text, "mapped text before termination")
	if plan.failure != nil {
		checkOpenAIFailureTools(t, g, plan, tools)
		assert.NotContains(t, string(captured.body), privateErrorText)
		assert.NotContains(t, string(captured.body), privateErrorBody)
		assert.Error(t, stream.Err(), plan.reason)
		assert.Empty(t, reason, "a failed stream must not finish successfully")
		assert.NotContains(t, frames, "[DONE]")
		checkErrorFrame(t, last, plan.failure.chat, "")
		return
	}
	require.NoError(t, stream.Err())
	assert.Equal(t, "[DONE]", last)
	assert.Equal(t, plan.finish.chat, reason)
	assert.Equal(t, plan.calls(), tools, "client function ID/name/arguments")
	checkChatUsage(t, plan.usage, usage)
}

func checkChatUsage(t *testing.T, want provider.Usage, got *openai.CompletionUsage) {
	t.Helper()
	if want.InputTokens.Total == nil || want.OutputTokens.Total == nil {
		assert.Nil(t, got, "Chat cannot represent partial usage totals")
		return
	}
	require.NotNil(t, got)
	assert.Equal(t, count(want.InputTokens.Total), got.PromptTokens)
	assert.Equal(t, count(want.OutputTokens.Total), got.CompletionTokens)
	assert.Equal(t, got.PromptTokens+got.CompletionTokens, got.TotalTokens)
	assert.Equal(t, count(want.InputTokens.CacheRead), got.PromptTokensDetails.CachedTokens)
	assert.Equal(t, count(want.OutputTokens.Reasoning), got.CompletionTokensDetails.ReasoningTokens)
}
