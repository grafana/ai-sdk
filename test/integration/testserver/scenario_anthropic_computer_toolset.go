package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

func init() {
	registerScenario("anthropic-computer-toolset", handleAnthropicComputerToolset)
}

type computerToolsetTransport struct{}

func (computerToolsetTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Body.Close(); err != nil {
		return nil, fmt.Errorf("closing Anthropic test request: %w", err)
	}
	const sse = `event: message_start
data: {"type":"message_start","message":{"id":"msg_toolset","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"usage":{"input_tokens":4,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"member","toolset_name":"computer","name":"screenshot","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}

`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sse)),
		Request:    r,
	}, nil
}

func handleAnthropicComputerToolset(w http.ResponseWriter, r *http.Request) {
	model := anthropic.New("test-key", "claude-opus-5-5", anthropic.WithRequestOptions(
		option.WithHTTPClient(&http.Client{Transport: computerToolsetTransport{}}), option.WithMaxRetries(0),
	))
	result := aisdk.StreamText(r.Context(), model,
		aisdk.WithModelMessages(provider.UserText("Look")),
		aisdk.WithTools(aisdk.ToolSet{"desktop": {
			Type: aisdk.UserToolProvider, ID: "anthropic.computer_toolset_20260801",
			Args: map[string]json.RawMessage{"configs": json.RawMessage(`{"zoom":{"enabled":false}}`)},
		}}),
	)
	if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
