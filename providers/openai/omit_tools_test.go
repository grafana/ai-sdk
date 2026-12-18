package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOmitFromRequestTools_Requests(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		for _, tc := range []struct {
			name                                                 string
			visible, allowed, forced, outputSchema, cacheOptions bool
		}{
			{name: "mixed", visible: true},
			{name: "all omitted"},
			{name: "allowed override", visible: true, allowed: true, forced: true},
			{name: "forced", forced: true},
			{name: "output schema", outputSchema: true},
			{name: "cache options", cacheOptions: true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				raw := json.RawMessage(`{"omitFromRequestTools":true}`)
				if tc.outputSchema {
					raw = json.RawMessage(`{"omitFromRequestTools":true,"outputSchema":{"type":"string"}}`)
				}
				hidden := allowedFunction("hidden")
				hidden.ProviderOptions = provider.ProviderOptions{"openai": provider.RawProviderOption{Key: "openai", Raw: raw}}
				call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, Tools: []provider.Tool{hidden}}
				if tc.visible {
					call.Tools = append(call.Tools, allowedFunction("visible"))
				}
				if tc.forced {
					call.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "hidden"}
				}
				if tc.allowed {
					call.ProviderOptions = withOpenAIOptions(OpenAIResponsesOptions{AllowedTools: &AllowedToolsOption{ToolNames: []string{"hidden", "visible"}}})
				}
				if tc.cacheOptions {
					call.ProviderOptions = withOpenAIOptions(OpenAIResponsesOptions{PromptCacheOptions: &PromptCacheOptions{Mode: "automatic"}})
				}
				if tc.outputSchema {
					call.Prompt = []provider.Message{provider.NewToolMessage(provider.ToolResultPart("call_1", "hidden", &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: "ok"}))}
				}
				before, err := json.Marshal(call)
				require.NoError(t, err)
				requests := 0
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					requests++
					var body map[string]any
					require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					tools, ok := body["tools"].([]any)
					require.True(t, ok, "tools must be an array: %v", body["tools"])
					if tc.visible {
						require.Len(t, tools, 1)
						assert.Equal(t, "visible", tools[0].(map[string]any)["name"])
					} else {
						assert.Empty(t, tools)
					}
					if tc.allowed {
						_, entries := allowedChoice(t, body)
						assert.Equal(t, []any{map[string]any{"type": "function", "name": "visible"}}, entries)
					}
					if tc.cacheOptions {
						assert.Equal(t, map[string]any{"mode": "automatic"}, body["prompt_cache_options"])
					}
					if tc.outputSchema {
						assert.Equal(t, `"ok"`, body["input"].([]any)[0].(map[string]any)["output"])
					}
					response := `{"id":"resp_1","model":"gpt-4o","object":"response","status":"completed","output":[]}`
					contentType := "application/json"
					if mode == "stream" {
						contentType = "text/event-stream"
						response = "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":0,\"response\":" + response + "}\n\n"
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
				})}
				model := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
				var warnings []provider.Warning
				if mode == "generate" {
					result, e := model.DoGenerate(t.Context(), call)
					err = e
					if result != nil {
						warnings = result.Warnings
					}
				} else {
					result, e := model.DoStream(t.Context(), call)
					err = e
					if result != nil {
						for part := range result.Stream {
							if part.Type == provider.PartStreamStart {
								warnings = part.Warnings
							}
						}
					}
				}
				if tc.forced && !tc.allowed {
					require.ErrorContains(t, err, `forcing tool "hidden"`)
					assert.Zero(t, requests)
				} else {
					require.NoError(t, err)
					assert.Equal(t, 1, requests)
				}
				if tc.allowed {
					assert.Contains(t, warnings, provider.Warning{Type: provider.WarnUnsupported, Feature: `allowedTools entry "hidden"`, Details: "tools omitted from the request tools array cannot be allow-listed; the tool is removed from the allowed tools"})
				}
				after, err := json.Marshal(call)
				require.NoError(t, err)
				assert.JSONEq(t, string(before), string(after))
			})
		}
	}
}

func TestOmitFromRequestTools_AdditionalToolsHistory(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			tools := additionalReplayTools()[:1]
			tools[0].ProviderOptions = provider.BuildProviderOptions(OpenAIToolOptions{
				OmitFromRequestTools: true,
				DeferLoading:         new(true),
			})
			history := additionalOptions(t, `{"openai":{"additionalTools":[{"type":"function","name":"lookup","parameters":{}}]}}`)
			body := captureAdditionalToolsRequest(t, provider.CallOptions{
				Tools:  tools,
				Prompt: additionalResultPrompt(history),
			}, mode == "stream")

			assert.JSONEq(t, "[]", string(body.Tools))
			want := additionalResult + "," + additionalToolItem("["+additionalFunction+"]")
			assert.JSONEq(t, "["+want+"]", string(body.Input))
		})
	}
}

func TestOmitFromRequestTools_CoreExecution(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(map[bool]string{true: "valid input", false: "invalid input"}[valid], func(t *testing.T) {
			var requests []map[string]any
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				requests = append(requests, body)
				events := transportEvents
				if len(requests) == 1 {
					arguments := `{"city":"London"}`
					if !valid {
						arguments = `{"city":123}`
					}
					item := map[string]any{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "hidden", "arguments": arguments, "status": "completed"}
					added, _ := json.Marshal(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "hidden", "arguments": ""}})
					done, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
					events = []string{transportEvents[0], string(added), string(done), transportEvents[2]}
				}
				response := transportResponse(req, true)
				response.Body = io.NopCloser(strings.NewReader(transportSSE(events)))
				return response, nil
			})}
			model := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
			var inputSchema schema.Schema
			require.NoError(t, json.Unmarshal([]byte(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`), &inputSchema))
			executions := 0
			result := aisdk.StreamText(t.Context(), model,
				aisdk.WithModelMessages(provider.UserText("weather")),
				aisdk.WithTools(aisdk.ToolSet{"hidden": {
					InputSchema:     inputSchema,
					ProviderOptions: provider.BuildProviderOptions(OpenAIToolOptions{OmitFromRequestTools: true}),
					Execute: func(_ context.Context, input json.RawMessage, _ aisdk.ToolExecutionOptions) (json.RawMessage, error) {
						executions++
						assert.JSONEq(t, `{"city":"London"}`, string(input))
						return json.RawMessage(`{"temperature":20}`), nil
					},
				}}),
				aisdk.WithStopWhen(aisdk.StepCountIs(2)),
			)
			for range result.FullStream() {
			}
			require.NoError(t, result.Err())
			require.Len(t, requests, 2)
			for _, request := range requests {
				assert.Equal(t, []any{}, request["tools"])
			}
			if valid {
				assert.Equal(t, 1, executions)
			} else {
				assert.Zero(t, executions)
			}
			input := requests[1]["input"].([]any)
			found := false
			for _, entry := range input {
				item := entry.(map[string]any)
				if item["type"] == "function_call_output" {
					found = true
					if valid {
						assert.Contains(t, item["output"], "temperature")
					} else {
						assert.Contains(t, item["output"], "city")
					}
				}
			}
			assert.True(t, found)
		})
	}
}

func TestOmitFromRequestTools_Options(t *testing.T) {
	for _, tc := range []struct {
		name        string
		options     OpenAIToolOptions
		wantOmitted bool
	}{
		{name: "zero"},
		{name: "false", options: OpenAIToolOptions{OmitFromRequestTools: false}},
		{name: "true", options: OpenAIToolOptions{OmitFromRequestTools: true}, wantOmitted: true},
		{name: "namespace", options: OpenAIToolOptions{OmitFromRequestTools: true, Namespace: &OpenAIToolNamespaceOptions{Name: "tools"}}, wantOmitted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := provider.BuildProviderOptions(tc.options)
			serialized, err := json.Marshal(options)
			require.NoError(t, err)
			var roundtrip provider.ProviderOptions
			require.NoError(t, json.Unmarshal(serialized, &roundtrip))
			body, warnings := buildBody(t, "gpt-4o", provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, Tools: []provider.Tool{{Type: provider.ToolTypeFunction, Name: "hidden", ProviderOptions: roundtrip}}})
			assert.Empty(t, warnings)
			if tc.wantOmitted {
				assert.Equal(t, []any{}, body["tools"])
			} else {
				assert.Len(t, body["tools"], 1)
			}
		})
	}
}
