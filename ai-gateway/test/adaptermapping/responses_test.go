package adaptermapping

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type responseProgress struct {
	id, kind        string
	done            *outputBlock
	call            callValue
	text, arguments string
	phase           int
	summaries       []string
	summaryDone     []int
}

func checkResponses(t *testing.T, server *httptest.Server, g golden, _ <-chan provider.CallOptions) {
	t.Helper()
	plan := expectedNative(t, "responses", g)
	body := nativeRequest(t, g, map[string]any{"input": prompt, "store": false, "stream": true}, func(name string) any {
		return map[string]any{"type": "function", "name": name, "parameters": json.RawMessage(objectSchema)}
	})
	httpClient, captured := captureClient(server)
	client := openai.NewClient(option.WithAPIKey("test"), option.WithBaseURL(server.URL+"/v1/"), option.WithHTTPClient(httpClient), option.WithMaxRetries(0))
	stream := client.Responses.NewStreaming(t.Context(), responses.ResponseNewParams{}, option.WithRequestBody("application/json", body))
	defer func() { _ = stream.Close() }()

	var responseID string
	var terminal *responses.Response
	var items []responseProgress
	var text []string
	events := 0
	for stream.Next() {
		event := stream.Current()
		assert.Nil(t, terminal, "event after the terminal response")
		assert.Equal(t, int64(events), event.SequenceNumber)
		if events < 2 {
			assert.Equal(t, []string{"response.created", "response.in_progress"}[events], event.Type)
		}
		events++
		switch event.Type {
		case "response.created":
			assert.Equal(t, 1, events)
			responseID = event.Response.ID
			assert.NotEmpty(t, responseID)
		case "response.in_progress":
			assert.Equal(t, 2, events)
			assert.Equal(t, responseID, event.Response.ID)
			assert.Empty(t, event.Response.Output)
		case "response.completed", "response.incomplete", "response.failed":
			terminal = &event.Response
			assert.Equal(t, responseID, terminal.ID)
			assert.Equal(t, "response."+string(terminal.Status), event.Type)
		case "response.output_item.added":
			require.Equal(t, int64(len(items)), event.OutputIndex)
			assert.NotEmpty(t, event.Item.ID)
			items = append(items, responseProgress{id: event.Item.ID, kind: event.Item.Type, call: callValue{ID: event.Item.CallID, Name: event.Item.Name}})
			assert.Contains(t, []string{"message", "function_call", "reasoning"}, event.Item.Type)
		default:
			require.True(t, event.OutputIndex >= 0 && int(event.OutputIndex) < len(items), "event before output_item.added: %s", event.Type)
			item := &items[event.OutputIndex]
			assert.Nil(t, item.done, "event after output_item.done")
			if event.Type != "response.output_item.done" {
				assert.Equal(t, item.id, event.ItemID)
			}
			switch event.Type {
			case "response.output_item.done":
				assert.Equal(t, item.id, event.Item.ID)
				assert.Equal(t, item.kind, event.Item.Type)
				block := responseBlock(t, event.Item)
				switch item.kind {
				case "message":
					assert.Equal(t, 3, item.phase, "text item must complete its content part")
				case "function_call":
					assert.Equal(t, 1, item.phase, "function item must complete its arguments")
					assert.Equal(t, item.call.ID, block.Call.ID)
					assert.Equal(t, item.call.Name, block.Call.Name)
				case "reasoning":
					for _, phase := range item.summaryDone {
						assert.Equal(t, 2, phase, "reasoning summary must complete its text and part")
					}
				}
				assert.Equal(t, item.text, block.Text)
				assert.Equal(t, item.arguments, block.Call.Arguments)
				assert.Equal(t, item.summaries, block.Summaries)
				item.done = &block
			case "response.output_text.delta":
				assert.Equal(t, "message", item.kind)
				assert.Equal(t, 1, item.phase, "text deltas belong inside a content part")
				item.text += event.Delta
				text = append(text, event.Delta)
			case "response.content_part.added", "response.output_text.done", "response.content_part.done":
				assert.Equal(t, "message", item.kind)
				assert.Zero(t, event.ContentIndex)
				require.Less(t, item.phase, 3)
				assert.Equal(t, []string{"response.content_part.added", "response.output_text.done", "response.content_part.done"}[item.phase], event.Type)
				if event.Type == "response.output_text.done" {
					assert.Equal(t, item.text, event.Text)
				} else {
					assert.Equal(t, item.text, event.Part.Text)
				}
				item.phase++
			case "response.function_call_arguments.delta", "response.function_call_arguments.done":
				assert.Equal(t, "function_call", item.kind)
				assert.Zero(t, item.phase, "argument event after arguments.done")
				if event.Type == "response.function_call_arguments.delta" {
					item.arguments += event.Delta
				} else {
					assert.Equal(t, item.arguments, event.Arguments)
					item.phase++
				}
			case "response.reasoning_summary_part.added":
				require.Equal(t, int64(len(item.summaries)), event.SummaryIndex)
				item.summaries = append(item.summaries, "")
				item.summaryDone = append(item.summaryDone, 0)
			case "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_summary_part.done":
				require.True(t, event.SummaryIndex >= 0 && int(event.SummaryIndex) < len(item.summaries), "event before reasoning_summary_part.added")
				switch event.Type {
				case "response.reasoning_summary_text.delta":
					assert.Zero(t, item.summaryDone[event.SummaryIndex])
					item.summaries[event.SummaryIndex] += event.Delta
				case "response.reasoning_summary_text.done":
					assert.Zero(t, item.summaryDone[event.SummaryIndex])
					assert.Equal(t, item.summaries[event.SummaryIndex], event.Text)
					item.summaryDone[event.SummaryIndex]++
				case "response.reasoning_summary_part.done":
					assert.Equal(t, 1, item.summaryDone[event.SummaryIndex])
					assert.Equal(t, item.summaries[event.SummaryIndex], event.Part.Text)
					item.summaryDone[event.SummaryIndex]++
				}
			default:
				assert.Fail(t, "unexpected Responses event", event.Type)
			}
		}
	}
	if g.setup != nil {
		require.Error(t, stream.Err())
		assert.Equal(t, rateLimited.http, captured.status)
		checkErrorFrame(t, string(captured.body), rateLimited.responses, "")
		return
	}
	require.NoError(t, stream.Err())
	require.Equal(t, 200, captured.status)
	assert.Equal(t, len(sseData(t, captured.body)), events, "SDK must read the full event sequence")
	require.NotNil(t, terminal, "missing terminal response")
	assert.Equal(t, modelID, string(terminal.Model))
	assert.Equal(t, plan.textDeltas, text, "mapped text before termination")
	if plan.failure != nil {
		var advertised, finalCalls []callValue
		for _, item := range items {
			if item.kind == "function_call" {
				advertised = append(advertised, callValue{item.call.ID, item.call.Name, item.arguments})
			}
		}
		for _, item := range terminal.Output {
			if item.Type == "function_call" {
				finalCalls = append(finalCalls, callValue{item.CallID, item.Name, item.AsFunctionCall().Arguments})
			}
		}
		checkOpenAIFailureTools(t, g, plan, advertised)
		assert.Equal(t, advertised, finalCalls, "failed response must not introduce another function")
		for _, i := range plan.closedText {
			require.Less(t, i, len(items), "missing text item before error")
			require.Less(t, i, len(terminal.Output), "failed response must retain completed text")
			assert.Equal(t, &plan.blocks[i], items[i].done, "closed text must complete before the error")
			assert.Equal(t, plan.blocks[i], responseBlock(t, terminal.Output[i]))
		}
		assert.Equal(t, "failed", string(terminal.Status), plan.reason)
		assert.Equal(t, plan.failure.responses, string(terminal.Error.Code), plan.reason)
		assert.NotContains(t, string(captured.body), privateErrorText)
		assert.NotContains(t, string(captured.body), privateErrorBody)
		return
	}
	assert.False(t, terminal.JSON.Error.Valid())
	assert.Equal(t, plan.finish.responses, string(terminal.Status))
	assert.Equal(t, plan.finish.incomplete, string(terminal.IncompleteDetails.Reason))
	require.Len(t, items, len(plan.blocks))
	require.Len(t, terminal.Output, len(plan.blocks))
	for i, output := range terminal.Output {
		assert.Equal(t, items[i].id, output.ID)
		assert.Equal(t, &plan.blocks[i], items[i].done, "output_item.done block %d", i)
		assert.Equal(t, plan.blocks[i], responseBlock(t, output), "terminal output block %d", i)
	}
	checkResponsesUsage(t, plan.usage, *terminal)
}

func responseBlock(t *testing.T, item responses.ResponseOutputItemUnion) outputBlock {
	t.Helper()
	switch item.Type {
	case "message":
		assert.Equal(t, "assistant", item.Role)
		require.Len(t, item.Content, 1)
		assert.Equal(t, "output_text", item.Content[0].Type)
		return outputBlock{Kind: "text", Text: item.Content[0].Text}
	case "function_call":
		return outputBlock{Kind: "function", Call: callValue{item.CallID, item.Name, item.AsFunctionCall().Arguments}}
	case "reasoning":
		assert.False(t, item.JSON.EncryptedContent.Valid())
		block := outputBlock{Kind: "reasoning"}
		for _, s := range item.Summary {
			assert.Equal(t, "summary_text", string(s.Type))
			block.Summaries = append(block.Summaries, s.Text)
		}
		return block
	default:
		require.FailNow(t, "unexpected Responses output item type", item.Type)
		return outputBlock{}
	}
}

func checkResponsesUsage(t *testing.T, want provider.Usage, got responses.Response) {
	t.Helper()
	if want.InputTokens.Total == nil || want.OutputTokens.Total == nil {
		assert.False(t, got.JSON.Usage.Valid(), "Responses cannot represent partial usage totals")
		return
	}
	require.True(t, got.JSON.Usage.Valid(), "missing usage")
	u := got.Usage
	assert.Equal(t, count(want.InputTokens.Total), u.InputTokens)
	assert.Equal(t, count(want.OutputTokens.Total), u.OutputTokens)
	assert.Equal(t, u.InputTokens+u.OutputTokens, u.TotalTokens)
	assert.Equal(t, count(want.InputTokens.CacheRead), u.InputTokensDetails.CachedTokens)
	assert.Equal(t, count(want.InputTokens.CacheWrite), u.InputTokensDetails.CacheWriteTokens)
	assert.Equal(t, count(want.OutputTokens.Reasoning), u.OutputTokensDetails.ReasoningTokens)
}
