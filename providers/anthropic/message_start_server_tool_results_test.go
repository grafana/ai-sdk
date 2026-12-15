package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessageStart_WebSearchToolResultAndSources(t *testing.T) {
	events := []anthropic.BetaRawMessageStreamEventUnion{
		unmarshalEvent(t, `{
			"type": "message_start",
			"message": {
				"id": "msg_resumed_1",
				"type": "message",
				"role": "assistant",
				"model": "claude-sonnet-4-6",
				"content": [
					{
						"type": "tool_use",
						"id": "toolu_1",
						"name": "get_file",
						"input": {"path": "README.md"},
						"caller": {"type": "code_execution_20250825", "tool_id": "srvtoolu_ce_1"}
					},
					{
						"type": "web_search_tool_result",
						"tool_use_id": "srvtoolu_ws_1",
						"caller": {"type": "code_execution_20250825", "tool_id": "srvtoolu_ce_1"},
						"content": [
							{
								"type": "web_search_result",
								"url": "https://example.com/docs",
								"title": "Example Docs",
								"page_age": null,
								"encrypted_content": "enc_payload_1"
							}
						]
					}
				],
				"stop_reason": null,
				"usage": {"input_tokens": 10, "output_tokens": 0}
			}
		}`),
		unmarshalEvent(t, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`),
		unmarshalEvent(t, `{"type":"message_stop"}`),
	}

	parts := collectParts(events)

	var types []provider.StreamPartType
	for _, p := range parts {
		types = append(types, p.Type)
	}
	// Verify upstream order: tool-call before web_search tool-result and source, then finish.
	toolCallIdx := -1
	toolResultIdx := -1
	sourceIdx := -1
	finishIdx := -1
	for i, p := range parts {
		switch p.Type {
		case provider.PartToolCall:
			toolCallIdx = i
		case provider.PartToolResult:
			toolResultIdx = i
		case provider.PartSource:
			sourceIdx = i
		case provider.PartFinish:
			finishIdx = i
		}
	}
	require.Greater(t, toolCallIdx, -1, "expected PartToolCall in %v", types)
	require.Greater(t, toolResultIdx, toolCallIdx, "expected PartToolResult after PartToolCall in %v", types)
	require.Greater(t, sourceIdx, toolResultIdx, "expected PartSource after PartToolResult in %v", types)
	require.Greater(t, finishIdx, sourceIdx, "expected PartFinish after PartSource in %v", types)

	// Verify deferred tool_use call and caller metadata.
	tc := parts[toolCallIdx]
	assert.Equal(t, "toolu_1", tc.ToolCallID)
	assert.Equal(t, "get_file", tc.ToolName)
	var tcMeta map[string]any
	require.NoError(t, json.Unmarshal(tc.ProviderMetadata["anthropic"], &tcMeta))
	assert.Equal(t, map[string]any{"type": "code_execution_20250825", "toolId": "srvtoolu_ce_1"}, tcMeta["caller"])

	// Verify provider-executed web_search tool-result with pageAge: null, encryptedContent, and caller metadata.
	tr := parts[toolResultIdx]
	assert.Equal(t, "srvtoolu_ws_1", tr.ToolCallID)
	assert.Equal(t, "web_search", tr.ToolName)
	assert.True(t, tr.ProviderExecuted)
	assert.False(t, tr.IsError)
	var trMeta map[string]any
	require.NoError(t, json.Unmarshal(tr.ProviderMetadata["anthropic"], &trMeta))
	assert.Equal(t, map[string]any{"type": "code_execution_20250825", "toolId": "srvtoolu_ce_1"}, trMeta["caller"])

	var results []map[string]any
	require.NoError(t, json.Unmarshal(tr.Result, &results))
	require.Len(t, results, 1)
	assert.Equal(t, "https://example.com/docs", results[0]["url"])
	assert.Equal(t, "Example Docs", results[0]["title"])
	assert.Equal(t, "enc_payload_1", results[0]["encryptedContent"])
	pageAge, hasPageAge := results[0]["pageAge"]
	assert.True(t, hasPageAge, "expected pageAge key to be present")
	assert.Nil(t, pageAge)

	// Verify URL source part.
	src := parts[sourceIdx]
	require.NotNil(t, src.Source)
	assert.Equal(t, provider.SourceTypeURL, src.Source.SourceType)
	assert.Equal(t, "https://example.com/docs", src.Source.URL)
	assert.Equal(t, "Example Docs", src.Source.Title)
	var srcMeta map[string]any
	require.NoError(t, json.Unmarshal(src.Source.ProviderMetadata["anthropic"], &srcMeta))
	srcPageAge, hasSrcPageAge := srcMeta["pageAge"]
	assert.True(t, hasSrcPageAge, "expected pageAge key in source metadata")
	assert.Nil(t, srcPageAge)
}

func TestMessageStart_ServerToolResultTypes(t *testing.T) {
	t.Run("web_fetch_tool_result", func(t *testing.T) {
		events := []anthropic.BetaRawMessageStreamEventUnion{
			unmarshalEvent(t, `{
				"type": "message_start",
				"message": {
					"id": "msg_wf",
					"type": "message",
					"role": "assistant",
					"model": "claude-sonnet-4-6",
					"content": [
						{
							"type": "web_fetch_tool_result",
							"tool_use_id": "srvtoolu_wf_1",
							"content": {
								"type": "web_fetch_result",
								"url": "https://example.com/page",
								"retrieved_at": "2026-01-01T00:00:00Z",
								"content": {
									"type": "document",
									"title": "Fetched Page",
									"source": {
										"type": "text",
										"media_type": "text/plain",
										"data": "hello world"
									}
								}
							}
						}
					],
					"usage": {"input_tokens": 10, "output_tokens": 0}
				}
			}`),
		}
		parts := collectParts(events)
		var tr *provider.StreamPart
		for i := range parts {
			if parts[i].Type == provider.PartToolResult {
				tr = &parts[i]
			}
		}
		require.NotNil(t, tr, "expected web_fetch PartToolResult")
		assert.Equal(t, "srvtoolu_wf_1", tr.ToolCallID)
		assert.Equal(t, "web_fetch", tr.ToolName)
		assert.True(t, tr.ProviderExecuted)
		assert.False(t, tr.IsError)
	})

	t.Run("code_execution_tool_result", func(t *testing.T) {
		events := []anthropic.BetaRawMessageStreamEventUnion{
			unmarshalEvent(t, `{
				"type": "message_start",
				"message": {
					"id": "msg_ce",
					"type": "message",
					"role": "assistant",
					"model": "claude-sonnet-4-6",
					"content": [
						{
							"type": "code_execution_tool_result",
							"tool_use_id": "srvtoolu_ce_1",
							"content": {
								"type": "code_execution_result",
								"stdout": "42\n",
								"stderr": "",
								"return_code": 0,
								"content": []
							}
						}
					],
					"usage": {"input_tokens": 10, "output_tokens": 0}
				}
			}`),
		}
		parts := collectParts(events)
		var tr *provider.StreamPart
		for i := range parts {
			if parts[i].Type == provider.PartToolResult {
				tr = &parts[i]
			}
		}
		require.NotNil(t, tr, "expected code_execution PartToolResult")
		assert.Equal(t, "srvtoolu_ce_1", tr.ToolCallID)
		assert.Equal(t, "code_execution", tr.ToolName)
		assert.True(t, tr.ProviderExecuted)
		assert.False(t, tr.IsError)
	})

	t.Run("mcp_tool_result_matching_call", func(t *testing.T) {
		events := []anthropic.BetaRawMessageStreamEventUnion{
			unmarshalEvent(t, `{
				"type": "message_start",
				"message": {
					"id": "msg_mcp",
					"type": "message",
					"role": "assistant",
					"model": "claude-sonnet-4-6",
					"content": [
						{
							"type": "mcp_tool_use",
							"id": "mcptoolu_1",
							"name": "lookup",
							"server_name": "docs",
							"input": {"q": "x"}
						},
						{
							"type": "mcp_tool_result",
							"tool_use_id": "mcptoolu_1",
							"is_error": false,
							"content": [{"type": "text", "text": "mcp ok"}]
						}
					],
					"usage": {"input_tokens": 10, "output_tokens": 0}
				}
			}`),
		}
		parts := collectParts(events)
		var call, tr *provider.StreamPart
		for i := range parts {
			switch parts[i].Type {
			case provider.PartToolCall:
				call = &parts[i]
			case provider.PartToolResult:
				tr = &parts[i]
			}
		}
		require.NotNil(t, call, "expected mcp PartToolCall")
		assert.Equal(t, "mcptoolu_1", call.ToolCallID)
		assert.Equal(t, "lookup", call.ToolName)
		assert.True(t, call.ProviderExecuted)
		require.NotNil(t, call.ProviderMetadata)
		var callMeta map[string]string
		require.NoError(t, json.Unmarshal(call.ProviderMetadata["anthropic"], &callMeta))
		assert.Equal(t, "mcp-tool-use", callMeta["type"])
		assert.Equal(t, "docs", callMeta["serverName"])

		require.NotNil(t, tr, "expected mcp PartToolResult")
		assert.Equal(t, "mcptoolu_1", tr.ToolCallID)
		assert.Equal(t, "lookup", tr.ToolName)
		assert.False(t, tr.IsError)
		require.NotNil(t, tr.Dynamic)
		assert.True(t, *tr.Dynamic)
		assert.JSONEq(t, `[{"type":"text","text":"mcp ok"}]`, string(tr.Result))
		require.NotNil(t, tr.ProviderMetadata)
		var resultMeta map[string]string
		require.NoError(t, json.Unmarshal(tr.ProviderMetadata["anthropic"], &resultMeta))
		assert.Equal(t, "mcp-tool-use", resultMeta["type"])
		assert.Equal(t, "docs", resultMeta["serverName"])
	})

	t.Run("mcp_tool_result_missing_call", func(t *testing.T) {
		events := []anthropic.BetaRawMessageStreamEventUnion{
			unmarshalEvent(t, `{
				"type": "message_start",
				"message": {
					"id": "msg_mcp_missing",
					"type": "message",
					"role": "assistant",
					"model": "claude-sonnet-4-6",
					"content": [
						{
							"type": "mcp_tool_result",
							"tool_use_id": "mcptoolu_missing",
							"is_error": false,
							"content": [{"type": "text", "text": "mcp ok"}]
						}
					],
					"usage": {"input_tokens": 10, "output_tokens": 0}
				}
			}`),
		}
		parts := collectParts(events)
		var tr *provider.StreamPart
		for i := range parts {
			if parts[i].Type == provider.PartToolResult {
				tr = &parts[i]
			}
		}
		require.NotNil(t, tr, "expected mcp PartToolResult")
		assert.Equal(t, "mcptoolu_missing", tr.ToolCallID)
		assert.Empty(t, tr.ToolName)
		assert.Nil(t, tr.ProviderMetadata)
		assert.False(t, tr.IsError)
		require.NotNil(t, tr.Dynamic)
		assert.True(t, *tr.Dynamic)
		assert.JSONEq(t, `[{"type":"text","text":"mcp ok"}]`, string(tr.Result))
	})

	t.Run("content_block_start_unchanged", func(t *testing.T) {
		events := []anthropic.BetaRawMessageStreamEventUnion{
			unmarshalEvent(t, `{"type":"message_start","message":{"id":"msg_cbs","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`),
			unmarshalEvent(t, `{
				"type": "content_block_start",
				"index": 0,
				"content_block": {
					"type": "web_search_tool_result",
					"tool_use_id": "srvtoolu_ws_cbs",
					"content": [
						{
							"type": "web_search_result",
							"url": "https://example.com/cbs",
							"title": "CBS Page",
							"page_age": null,
							"encrypted_content": "enc_cbs"
						}
					]
				}
			}`),
		}
		parts := collectParts(events)
		var tr, src *provider.StreamPart
		for i := range parts {
			switch parts[i].Type {
			case provider.PartToolResult:
				tr = &parts[i]
			case provider.PartSource:
				src = &parts[i]
			}
		}
		require.NotNil(t, tr)
		assert.Equal(t, "srvtoolu_ws_cbs", tr.ToolCallID)
		assert.Equal(t, "web_search", tr.ToolName)
		assert.True(t, tr.ProviderExecuted)
		require.NotNil(t, src)
		require.NotNil(t, src.Source)
		assert.Equal(t, "https://example.com/cbs", src.Source.URL)
	})
}

func TestMessageStart_IncludeRawChunks_NoSyntheticRawParts(t *testing.T) {
	rawEvents := []string{
		`{"type":"message_start","message":{"id":"msg_raw_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"toolu_1","name":"get_file","input":{"path":"README.md"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_ws_1","content":[{"type":"web_search_result","url":"https://example.com/docs","title":"Example Docs","page_age":null,"encrypted_content":"enc_1"}]}],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	}

	model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			resp := transportResponse(r, true)
			resp.Body = io.NopCloser(strings.NewReader(transportSSE(rawEvents)))
			return resp, nil
		})}),
	))
	result, err := model.DoStream(t.Context(), provider.CallOptions{
		IncludeRawChunks: true,
	})
	require.NoError(t, err)

	var rawTypes []string
	var sawToolCall, sawToolResult, sawSource bool
	for part := range result.Stream {
		switch part.Type {
		case provider.PartRaw:
			var raw map[string]any
			require.NoError(t, json.Unmarshal(part.RawValue, &raw))
			rawTypes = append(rawTypes, raw["type"].(string))
		case provider.PartToolCall:
			sawToolCall = true
		case provider.PartToolResult:
			sawToolResult = true
		case provider.PartSource:
			sawSource = true
		}
	}

	assert.Equal(t, []string{"message_start", "message_delta", "message_stop"}, rawTypes)
	assert.True(t, sawToolCall, "expected PartToolCall")
	assert.True(t, sawToolResult, "expected PartToolResult")
	assert.True(t, sawSource, "expected PartSource")
}

func TestMessageStart_ResumedSearchReachesUI(t *testing.T) {
	searchStart := []string{
		`{"type":"message_start","message":{"id":"msg_search","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_search","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"docs\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_file","name":"get_file","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"notes.txt\"}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":4}}`,
		`{"type":"message_stop"}`,
	}
	resumed := []string{
		`{"type":"message_start","message":{"id":"msg_resumed","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"toolu_file_2","name":"get_file","input":{"path":"README.md"},"caller":{"type":"code_execution_20250825","tool_id":"srvtoolu_ce_1"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_search","caller":{"type":"code_execution_20250825","tool_id":"srvtoolu_ce_1"},"content":[{"type":"web_search_result","url":"https://example.com/docs","title":"Example Docs","page_age":null,"encrypted_content":"enc_payload_1"}]}],"stop_reason":null,"usage":{"input_tokens":20,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":3}}`,
		`{"type":"message_stop"}`,
	}
	model, bodies := scriptedAnthropicModel(t, [][]string{searchStart, resumed})
	result := aisdk.StreamText(t.Context(), model,
		aisdk.WithModelMessages(provider.UserText("find the docs")),
		aisdk.WithStopWhen(aisdk.StepCountIs(2)),
		aisdk.WithTools(aisdk.ToolSet{
			"get_file": {Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"notes"`), nil
			}},
		}),
	)
	message, err := aisdk.AssembleUIMessage(result.ToUIMessageStream(aisdk.WithUIMessageStreamSources(true)))
	require.NoError(t, err)
	require.NoError(t, result.Err())
	require.Len(t, result.Steps(), 2)
	require.Len(t, *bodies, 2)

	state, output, ok := uiToolOutput(message, "srvtoolu_search")
	require.True(t, ok, "search call %v", partTypes(message))
	assert.Equal(t, aisdk.ToolStateOutputAvailable, state)
	assert.Contains(t, string(output), "https://example.com/docs")

	var sawSource bool
	for _, part := range message.Parts {
		src, isSource := part.(aisdk.SourceURLPart)
		if isSource && src.URL == "https://example.com/docs" && src.Title == "Example Docs" {
			sawSource = true
		}
	}
	assert.True(t, sawSource, "expected the search URL in the UI message")
}

func TestMessageStart_MCPToolResultReplays(t *testing.T) {
	first := []string{
		`{"type":"message_start","message":{"id":"msg_mcp","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"mcp_tool_use","id":"mcptoolu_1","name":"lookup","server_name":"docs","input":{"q":"x"}},{"type":"mcp_tool_result","tool_use_id":"mcptoolu_1","is_error":false,"content":[{"type":"text","text":"mcp ok"}]}],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_file","name":"get_file","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"notes.txt\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	}
	second := []string{
		`{"type":"message_start","message":{"id":"msg_done","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":12,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
		`{"type":"message_stop"}`,
	}
	model, bodies := scriptedAnthropicModel(t, [][]string{first, second})
	result := aisdk.StreamText(t.Context(), model,
		aisdk.WithModelMessages(provider.UserText("look up")),
		aisdk.WithStopWhen(aisdk.StepCountIs(2)),
		aisdk.WithTools(aisdk.ToolSet{
			"get_file": {Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`"notes"`), nil
			}},
		}),
	)
	for range result.FullStream() {
	}
	require.NoError(t, result.Err())
	require.Len(t, *bodies, 2)

	replay := (*bodies)[1]
	assert.Contains(t, replay, `"type":"mcp_tool_use"`)
	assert.Contains(t, replay, `"name":"lookup"`)
	assert.Contains(t, replay, `"server_name":"docs"`)
	assert.Contains(t, replay, `"type":"mcp_tool_result"`)
	assert.Contains(t, replay, `"tool_use_id":"mcptoolu_1"`)
}

func scriptedAnthropicModel(t *testing.T, responses [][]string) (provider.LanguageModel, *[]string) {
	t.Helper()
	var bodies []string
	var n int
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, string(raw))
		if n >= len(responses) {
			return nil, io.ErrUnexpectedEOF
		}
		events := responses[n]
		n++
		resp := transportResponse(r, true)
		resp.Body = io.NopCloser(strings.NewReader(transportSSE(events)))
		return resp, nil
	})}
	model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(client)))
	return model, &bodies
}

func uiToolOutput(message aisdk.UIMessage, toolCallID string) (aisdk.ToolInvocationState, json.RawMessage, bool) {
	for _, part := range message.Parts {
		switch p := part.(type) {
		case aisdk.ToolInvocationPart:
			if p.ToolCallID == toolCallID {
				return p.State, p.Output, true
			}
		case aisdk.DynamicToolUIPart:
			if p.ToolCallID == toolCallID {
				return p.State, p.Output, true
			}
		}
	}
	return "", nil, false
}

func partTypes(message aisdk.UIMessage) []string {
	types := make([]string, 0, len(message.Parts))
	for _, part := range message.Parts {
		types = append(types, part.PartType())
	}
	return types
}
