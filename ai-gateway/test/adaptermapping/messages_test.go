package adaptermapping

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkMessages(t *testing.T, server *httptest.Server, g golden, _ <-chan provider.CallOptions) {
	t.Helper()
	plan := expectedNative(t, "messages", g)
	body := nativeRequest(t, g, map[string]any{
		"messages": []map[string]string{{"role": "user", "content": prompt}}, "stream": true, "max_tokens": 1024,
	}, func(name string) any {
		return map[string]any{"name": name, "input_schema": json.RawMessage(objectSchema)}
	})
	httpClient, captured := captureClient(server)
	client := anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey("test"), option.WithBaseURL(server.URL), option.WithHTTPClient(httpClient), option.WithMaxRetries(0))
	stream := client.Messages.NewStreaming(t.Context(), anthropic.MessageNewParams{}, option.WithRequestBody("application/json", body))
	defer func() { _ = stream.Close() }()

	var message anthropic.Message
	var open []bool
	var text, arguments []string
	var events int
	var stopped, thinkingUsage bool
	for stream.Next() {
		event := stream.Current()
		assert.False(t, stopped, "event after message_stop")
		assert.Equal(t, events == 0, event.Type == "message_start", "exactly one leading message_start")
		events++
		switch event.Type {
		case "message_start":
			assert.NotEmpty(t, event.Message.ID)
			assert.Equal(t, modelID, string(event.Message.Model))
			assert.Empty(t, event.Message.Content)
		case "content_block_start":
			open = append(open, true)
			arguments = append(arguments, "")
			assert.Contains(t, []string{"text", "tool_use"}, event.ContentBlock.Type)
		case "content_block_delta", "content_block_stop":
			require.True(t, event.Index >= 0 && int(event.Index) < len(open) && open[event.Index], "event for unopened or closed block: %s", event.RawJSON())
			switch {
			case event.Type == "content_block_stop":
				open[event.Index] = false
			case event.Delta.Type == "text_delta":
				assert.Equal(t, "text", message.Content[event.Index].Type)
				if event.Delta.Text != "" {
					text = append(text, event.Delta.Text)
				}
			default:
				assert.Equal(t, "input_json_delta", event.Delta.Type)
				assert.Equal(t, "tool_use", message.Content[event.Index].Type)
				arguments[event.Index] += event.Delta.PartialJSON
			}
		case "message_delta":
			assert.Empty(t, message.StopReason, "duplicate terminal message_delta")
			assert.NotContains(t, open, true, "all blocks must close before the stop reason")
			thinkingUsage = event.Usage.JSON.OutputTokensDetails.Valid()
		case "message_stop":
			assert.NotEmpty(t, message.StopReason)
			stopped = true
		default:
			assert.Fail(t, "unexpected Messages event", event.Type)
		}
		require.NoError(t, message.Accumulate(event))
	}
	if g.setup != nil {
		require.Error(t, stream.Err())
		assert.Equal(t, rateLimited.http, captured.status)
		checkErrorFrame(t, string(captured.body), "", rateLimited.messages)
		return
	}
	require.Equal(t, 200, captured.status, string(captured.body))
	frames := sseData(t, captured.body)
	require.NotEmpty(t, frames)
	err := stream.Err()
	if err != nil {
		events++
	}
	assert.Equal(t, len(frames), events, "the SDK must consume every event, with at most one terminal error")
	assert.NotContains(t, string(captured.body), privateErrorText)
	assert.NotContains(t, string(captured.body), privateErrorBody)
	if g.fixture == "openai/upstream/compaction/call-1" {
		t.Run("expected-failure_openai-compaction-dropped", func(t *testing.T) {
			require.Equal(t, "unsupported provider custom output: openai.compaction", plan.reason)
			require.NoError(t, err, "remove this expected failure once compaction fails safely")
			assert.True(t, stopped)
			shadow := g
			shadow.parts = slices.DeleteFunc(slices.Clone(g.parts), func(p provider.StreamPart) bool {
				return p.Type == provider.PartCustom && p.Kind == "openai.compaction"
			})
			checkMessagesSuccess(t, g.fixture, expectedNative(t, "messages", shadow), message, text, thinkingUsage)
		})
		return
	}
	if plan.failure != nil {
		checkMessagesFailure(t, g, plan, message, text, arguments, stopped, thinkingUsage, frames[len(frames)-1], err)
		return
	}
	require.NoError(t, err)
	assert.True(t, stopped, "missing message_stop")
	checkMessagesSuccess(t, g.fixture, plan, message, text, thinkingUsage)
}

func checkMessagesSuccess(t *testing.T, fixture string, plan nativePlan, message anthropic.Message, text []string, thinkingUsage bool) {
	t.Helper()
	assert.Equal(t, plan.finish.messages, string(message.StopReason))
	assert.Empty(t, message.StopSequence)
	assert.Equal(t, plan.textDeltas, text, "mapped text deltas")
	require.Len(t, message.Content, len(plan.blocks))
	for i, block := range message.Content {
		want := plan.blocks[i]
		if want.Kind == "text" {
			assert.Equal(t, "text", block.Type)
			assert.Equal(t, want.Text, block.Text)
		} else {
			assert.Equal(t, "tool_use", block.Type)
			assert.Equal(t, want.Call.ID, block.ID)
			assert.Equal(t, want.Call.Name, block.Name)
			assert.JSONEq(t, want.Call.Arguments, string(block.Input), "client function arguments")
		}
	}
	checkMessagesUsage(t, fixture, plan.usage, message.Usage, thinkingUsage)
}

func checkMessagesFailure(t *testing.T, g golden, plan nativePlan, message anthropic.Message, text, arguments []string, stopped, thinkingUsage bool, lastFrame string, streamErr error) {
	t.Helper()
	var emitted []callValue
	for i, block := range message.Content {
		if block.Type == "tool_use" {
			emitted = append(emitted, callValue{block.ID, block.Name, arguments[i]})
		}
	}
	switch strings.TrimSuffix(g.fixture, "/call-1") {
	case "openai/recorded/computer-call", "openai/upstream/apply-patch-continuation", "openai/upstream/apply-patch-delete",
		"openai/upstream/client-tool-search-1", "openai/upstream/custom-tool-continuation", "openai/upstream/local-shell-continuation",
		"openai/upstream/programmatic-tool-calling", "openai/upstream/shell":
		t.Run("expected-failure_non-function-tool-stops-successfully", func(t *testing.T) {
			require.NoError(t, streamErr, "remove this expected failure once the tool is refused before exposure")
			finish, usage := checkPinnedToolLeak(t, g, plan, emitted, text)
			assert.True(t, stopped)
			assert.Equal(t, finish, string(message.StopReason))
			checkMessagesUsage(t, g.fixture, usage, message.Usage, thinkingUsage)
		})
		return
	case "anthropic/recorded/code-execution-multi-step", "anthropic/recorded/multi-step-web-search", "anthropic/recorded/web-search-citations",
		"anthropic/upstream/advisor", "anthropic/upstream/advisor-cache-1h", "anthropic/upstream/advisor-stop-reasons",
		"anthropic/upstream/code-execution-1", "anthropic/upstream/code-execution-2", "anthropic/upstream/code-execution-file-upload",
		"anthropic/upstream/code-execution-pptx-skill", "anthropic/upstream/code-execution-prompt-cache", "anthropic/upstream/mcp",
		"anthropic/upstream/programmatic-tool-calling", "anthropic/upstream/tool-search-bm25", "anthropic/upstream/tool-search-deferred-bm25",
		"anthropic/upstream/tool-search-deferred-regex", "anthropic/upstream/tool-search-regex", "anthropic/upstream/web-fetch-tool",
		"anthropic/upstream/web-fetch-tool-20260209", "anthropic/upstream/web-search-tool", "openai/recorded/code-interpreter", "openai/recorded/web-search",
		"openai/upstream/code-interpreter", "openai/upstream/file-search", "openai/upstream/file-search-results", "openai/upstream/image-generation",
		"openai/upstream/mcp", "openai/upstream/mcp-tool-approval-1", "openai/upstream/mcp-tool-approval-3", "openai/upstream/mcp-tool-approval-4",
		"openai/upstream/shell-container", "openai/upstream/shell-skills", "openai/upstream/tool-search", "openai/upstream/web-search-tool":
		t.Run("expected-failure_hosted-tool-exposed-before-error", func(t *testing.T) {
			checkPinnedToolLeak(t, g, plan, emitted, text)
			assert.Equal(t, "upstream failure", checkErrorFrame(t, lastFrame, "", "api_error"))
		})
	default:
		checkCallPrefix(t, plan.calls(), emitted)
		assert.Equal(t, plan.textDeltas, text, "mapped text before termination")
	}
	assert.Error(t, streamErr, plan.reason)
	assert.False(t, stopped)
	assert.Empty(t, message.StopReason, "a failed stream must not finish successfully: %s", plan.reason)
	checkErrorFrame(t, lastFrame, "", plan.failure.messages)
}

func checkPinnedToolLeak(t *testing.T, g golden, contract nativePlan, got []callValue, text []string) (string, provider.Usage) {
	t.Helper()
	var leaked []callValue
	var deltas []string
	indices := map[string]int{}
	var finish string
	var usage provider.Usage
parts:
	for _, p := range g.parts {
		switch p.Type {
		case provider.PartToolResult, provider.PartToolApprovalRequest, provider.PartSource, provider.PartFile, provider.PartError:
			break parts
		case provider.PartToolInputStart:
			indices[p.ID] = len(leaked)
			leaked = append(leaked, callValue{ID: p.ID, Name: p.ToolName})
		case provider.PartToolInputDelta:
			leaked[indices[p.ID]].Arguments += p.Delta
		case provider.PartToolCall:
			if _, ok := indices[p.ToolCallID]; !ok {
				leaked = append(leaked, callValue{p.ToolCallID, p.ToolName, p.Input})
			}
		case provider.PartTextDelta:
			if p.Delta != "" {
				deltas = append(deltas, p.Delta)
			}
		case provider.PartFinish:
			finish, usage = finishes[p.FinishReason.Unified].messages, *p.Usage
		}
	}
	require.Greater(t, len(leaked), len(contract.calls()), "known failure must advertise an unsupported function")
	require.Len(t, got, len(leaked), "remove this expected failure once unsupported tools are refused before exposure")
	checkCallPrefix(t, leaked, got)
	for i, want := range leaked {
		if isJSONObject(want.Arguments) {
			assert.JSONEq(t, want.Arguments, got[i].Arguments)
		} else {
			assert.Equal(t, want.Arguments, got[i].Arguments)
		}
	}
	assert.Equal(t, deltas, text, "mapped text before termination")
	return finish, usage
}

func checkMessagesUsage(t *testing.T, fixture string, want provider.Usage, got anthropic.Usage, thinkingUsage bool) {
	t.Helper()
	uncached := count(want.InputTokens.NoCache)
	if want.InputTokens.NoCache == nil && want.InputTokens.Total != nil {
		uncached = count(want.InputTokens.Total) - count(want.InputTokens.CacheRead) - count(want.InputTokens.CacheWrite)
	}
	assert.Equal(t, uncached, got.InputTokens)
	assert.Equal(t, count(want.InputTokens.CacheRead), got.CacheReadInputTokens)
	assert.Equal(t, count(want.InputTokens.CacheWrite), got.CacheCreationInputTokens)
	assert.Equal(t, count(want.OutputTokens.Total), got.OutputTokens)
	thinking := count(want.OutputTokens.Reasoning)
	switch strings.TrimSuffix(fixture, "/call-1") {
	case "anthropic/recorded/thinking-parallel-tools", "anthropic/recorded/thinking-text", "anthropic/recorded/thinking-tool-signature-roundtrip",
		"anthropic/recorded/thinking-tool-use", "anthropic/recorded/usage-thinking-tokens", "openai/recorded/reasoning-text",
		"openai/upstream/local-shell-continuation", "openai/upstream/mcp-tool-approval-2", "openai/upstream/phase", "openai/upstream/programmatic-tool-calling", "openai/upstream/rotated-item-ids":
		t.Run("expected-failure_missing-thinking-token-usage", func(t *testing.T) {
			assert.Positive(t, thinking, "fixture must report thinking tokens")
			assert.False(t, thinkingUsage, "remove this expected failure once thinking-token usage is represented")
			assert.Zero(t, got.OutputTokensDetails.ThinkingTokens)
		})
	default:
		if thinking <= count(want.OutputTokens.Total) {
			assert.Equal(t, thinking, got.OutputTokensDetails.ThinkingTokens, "output_tokens_details.thinking_tokens")
		} else {
			assert.False(t, thinkingUsage, "do not report thinking tokens that exceed the inclusive total")
		}
	}
}
