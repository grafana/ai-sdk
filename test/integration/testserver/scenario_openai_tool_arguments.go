package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
)

func init() { registerScenario("openai-tool-arguments", handleOpenAIToolArguments) }

type openAIToolArgumentsTransport struct{}

func (openAIToolArgumentsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Body.Close(); err != nil {
		return nil, fmt.Errorf("closing OpenAI test request: %w", err)
	}
	const sse = `data: {"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"code_interpreter_call","id":"ci_1","status":"in_progress","container_id":"ctr\"\\☃","code":"","outputs":[]}}

data: {"type":"response.code_interpreter_call_code.done","sequence_number":2,"output_index":0,"item_id":"ci_1","code":"print(\"☃\")\n"}

data: {"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"type":"code_interpreter_call","id":"ci_1","status":"completed","container_id":"ctr\"\\☃","code":"print(\"☃\")\n","outputs":[]}}

data: {"type":"response.output_item.added","sequence_number":4,"output_index":1,"item":{"type":"apply_patch_call","id":"ap_1","call_id":"call\"\\","status":"in_progress","operation":{"type":"update_file","path":"src/\"x\\y\".txt","diff":""}}}

data: {"type":"response.apply_patch_call_operation_diff.delta","sequence_number":5,"output_index":1,"delta":"preview \""}

data: {"type":"response.apply_patch_call_operation_diff.delta","sequence_number":6,"output_index":1,"delta":"\\\n"}

data: {"type":"response.apply_patch_call_operation_diff.done","sequence_number":7,"output_index":1,"diff":"final \"\\\n"}

data: {"type":"response.output_item.done","sequence_number":8,"output_index":1,"item":{"type":"apply_patch_call","id":"ap_1","call_id":"call\"\\","status":"completed","operation":{"type":"update_file","path":"src/\"x\\y\".txt","diff":"final \"\\\n"}}}

data: {"type":"response.completed","sequence_number":9,"response":{"id":"resp_1","created_at":1,"model":"gpt-4o","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}}}

`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sse)),
		Request:    r,
	}, nil
}

func handleOpenAIToolArguments(w http.ResponseWriter, r *http.Request) {
	client := &http.Client{Transport: openAIToolArgumentsTransport{}}
	model := openai.NewResponses("test-key", "gpt-4o", openai.WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
	result := aisdk.StreamText(r.Context(), model,
		aisdk.WithModelMessages(provider.UserText("Construct a tool call.")),
		aisdk.WithTools(aisdk.ToolSet{
			"python": {Type: aisdk.UserToolProvider, ID: "openai.code_interpreter"},
			"patch":  {Type: aisdk.UserToolProvider, ID: "openai.apply_patch"},
		}),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
