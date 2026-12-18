package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type streamErrorCase struct {
	name          string
	errorType     string
	initialStatus int
	streamStatus  int
	retry         bool
}

// The classification mirrors upstream's getAnthropicStreamErrorMetadata. An
// unclassified type fails a call with a server error but keeps no status on a
// mid-stream error part.
var streamErrorCases = []streamErrorCase{
	{name: "overloaded", errorType: "overloaded_error", initialStatus: 529, streamStatus: 529, retry: true},
	{name: "api", errorType: "api_error", initialStatus: 500, streamStatus: 500, retry: true},
	{name: "rate limit", errorType: "rate_limit_error", initialStatus: 429, streamStatus: 429, retry: true},
	{name: "request too large", errorType: "request_too_large", initialStatus: 413, streamStatus: 413},
	{name: "authentication", errorType: "authentication_error", initialStatus: 401, streamStatus: 401},
	{name: "permission", errorType: "permission_error", initialStatus: 403, streamStatus: 403},
	{name: "not found", errorType: "not_found_error", initialStatus: 404, streamStatus: 404},
	{name: "billing", errorType: "billing_error", initialStatus: 400, streamStatus: 400},
	{name: "invalid request", errorType: "invalid_request_error", initialStatus: 400, streamStatus: 400},
	{name: "unclassified", errorType: "future_error", initialStatus: 500},
}

func TestSafeguardsTransportFailure(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			var calls atomic.Int32
			type capturedRequest struct {
				body  map[string]json.RawMessage
				betas []string
			}
			requests := make(chan capturedRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				requests <- capturedRequest{body: body, betas: r.Header.Values("anthropic-beta")}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"provider failed"}}`))
			}))
			defer server.Close()
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithBaseURL(server.URL), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0)))
			maxTokens := 1024
			opts := provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hello")}, MaxOutputTokens: &maxTokens,
				ProviderOptions: provider.BuildProviderOptions(AnthropicOptions{Safeguards: []AnthropicSafeguard{{Type: AnthropicSafeguardDangerousToolUse}}}),
			}
			if stream {
				result, err := model.DoStream(context.Background(), opts)
				assert.Nil(t, result)
				require.Error(t, err)
			} else {
				result, err := model.DoGenerate(context.Background(), opts)
				assert.Nil(t, result)
				require.Error(t, err)
			}
			require.EqualValues(t, 1, calls.Load())
			captured := <-requests
			assert.JSONEq(t, `[{"type":"dangerous_tool_use"}]`, string(captured.body["safeguards"]))
			assert.Contains(t, captured.betas, "dangerous-tool-use-2026-09-03")
		})
	}
}

func TestSafeguardsMalformedStreamPartError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: message_start\ndata: "+`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`+"\n\n")
		_, _ = fmt.Fprint(w, "event: message_delta\ndata: "+`{"type":"message_delta","delta":{"stop_reason":"end_turn","safeguard_results":[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{"toolu_01":{"type":1,"explanation":"private-verdict"}}}}]},"usage":{"output_tokens":1}}`+"\n\n")
	}))
	defer server.Close()
	model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithBaseURL(server.URL), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0)))
	result, err := model.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
	require.NoError(t, err)
	var errors, finishes int
	for part := range result.Stream {
		switch part.Type {
		case provider.PartError:
			errors++
			require.NotNil(t, part.APICallError)
			assert.NotContains(t, part.APICallError.Message, "private-verdict")
		case provider.PartFinish:
			finishes++
		}
	}
	assert.Equal(t, 1, errors)
	assert.Zero(t, finishes)
}

func TestDoStream_InitialSSEError(t *testing.T) {
	for _, tc := range streamErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			model, closeServer := newSSEErrorModel(t, tc.errorType, false)
			defer closeServer()

			result, err := model.DoStream(context.Background(), provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hello")},
			})

			require.Error(t, err)
			assert.Nil(t, result)
			apiErr := requireAPICallError(t, err, tc.errorType)
			assert.Equal(t, tc.initialStatus, apiErr.StatusCode)
			assert.Equal(t, tc.retry, apiErr.IsRetryable)
			assert.Equal(t, "failed", apiErr.Message)
			assert.JSONEq(t, fmt.Sprintf(`{"type":%q,"message":"failed"}`, tc.errorType), apiErr.ResponseBody)
			assert.Contains(t, apiErr.URL, "/v1/messages")
		})
	}
}

func TestDoStream_RawInitialError(t *testing.T) {
	for _, tc := range streamErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			m, closeServer := newSSEErrorModel(t, tc.errorType, false)
			defer closeServer()
			result, err := m.DoStream(t.Context(), provider.CallOptions{IncludeRawChunks: true})
			require.Error(t, err)
			assert.Nil(t, result)
			apiErr := requireAPICallError(t, err, tc.errorType)
			assert.Equal(t, tc.initialStatus, apiErr.StatusCode)
			assert.Equal(t, tc.retry, apiErr.IsRetryable)
		})
	}
}

func TestDoStream_PostOutputSSEError(t *testing.T) {
	for _, tc := range streamErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			model, closeServer := newSSEErrorModel(t, tc.errorType, true)
			defer closeServer()

			result, err := model.DoStream(context.Background(), provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hello")},
			})
			require.NoError(t, err)

			var text string
			var responseID string
			var apiErr *provider.APICallError
			var parts []provider.StreamPart
			for part := range result.Stream {
				parts = append(parts, part)
				if part.Type == provider.PartResponseMeta {
					responseID = part.ResponseID
				}
				if part.Type == provider.PartTextDelta {
					text += part.Delta
				}
				if part.Type == provider.PartError {
					apiErr = part.APICallError
				}
			}

			require.NotEmpty(t, parts)
			assert.Equal(t, provider.PartStreamStart, parts[0].Type)
			assert.Equal(t, "msg_test", responseID)
			assert.Equal(t, "Hello", text)
			require.NotNil(t, apiErr)
			apiErr = requireAPICallError(t, apiErr, tc.errorType)
			assert.Equal(t, tc.streamStatus, apiErr.StatusCode)
			assert.Equal(t, tc.retry, apiErr.IsRetryable)
			assert.Equal(t, "failed", apiErr.Message)
			require.NotNil(t, apiErr.Stream)
			assert.Equal(t, provider.StreamErrorProvider, apiErr.Stream.Origin)
			assert.Equal(t, new(tc.errorType), apiErr.Stream.Type)
			assert.Equal(t, tc.streamStatus, apiErr.Stream.StatusCode)
			assert.Equal(t, tc.retry, apiErr.Stream.IsRetryable)
		})
	}
}

func TestDoStream_ExplicitStreamErrorMetadata(t *testing.T) {
	const native = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded","code":17,"statusCode":418,"isRetryable":false,"data":"provider canary"}}`
	for _, tc := range []struct {
		name   string
		events []string
		setup  bool
	}{
		{"setup", []string{native}, true},
		{"established", []string{transportEvents[0], native}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = io.NopCloser(strings.NewReader(transportSSE(tc.events)))
				return response, nil
			})}
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(client)))
			result, err := model.DoStream(t.Context(), provider.CallOptions{})
			if tc.setup {
				api := requireAPICallError(t, err, "overloaded_error")
				assert.Equal(t, 529, api.StatusCode)
				assert.True(t, api.IsRetryable)
				assert.Nil(t, api.Stream)
				return
			}
			require.NoError(t, err)
			var api *provider.APICallError
			for part := range result.Stream {
				if part.Type == provider.PartError {
					api = part.APICallError
					assert.Empty(t, part.Disposition)
				}
			}
			require.NotNil(t, api)
			require.NotNil(t, api.Stream)
			assert.Equal(t, 529, api.StatusCode)
			assert.True(t, api.IsRetryable)
			assert.JSONEq(t, native, string(api.Data))
			assert.Equal(t, 418, api.Stream.StatusCode)
			assert.False(t, api.Stream.IsRetryable)
			assert.Equal(t, json.RawMessage(`17`), api.Stream.Code)
			assert.JSONEq(t, `"provider canary"`, string(api.Stream.Data))
		})
	}
}

func TestDoStream_WarningsFollowSuccessfulPreflight(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"unknown-model\",\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n")
		_, _ = fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}\n\n")
		_, _ = fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	model := New("test-key", "unknown-model",
		WithRequestOptions(
			option.WithBaseURL(server.URL),
			option.WithHTTPClient(server.Client()),
			option.WithMaxRetries(0),
		),
	)
	result, err := model.DoStream(context.Background(), provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hello")},
	})
	require.NoError(t, err)

	var parts []provider.StreamPart
	for part := range result.Stream {
		parts = append(parts, part)
	}
	require.NotEmpty(t, parts)
	assert.Equal(t, provider.PartStreamStart, parts[0].Type)
	require.NotEmpty(t, parts[0].Warnings)
	for _, part := range parts {
		if part.Type == provider.PartFinish {
			assert.Empty(t, part.Warnings)
			return
		}
	}
	t.Fatal("missing finish part")
}

func newSSEErrorModel(t *testing.T, errorType string, afterOutput bool) (provider.LanguageModel, func()) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if afterOutput {
			_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude-test\",\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n")
		}
		_, _ = fmt.Fprintf(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":%q,\"message\":\"failed\"}}\n\n", errorType)
	}))

	model := New("test-key", "claude-test",
		WithRequestOptions(
			option.WithBaseURL(server.URL),
			option.WithHTTPClient(server.Client()),
			option.WithMaxRetries(0),
		),
	)
	return model, server.Close
}

func requireAPICallError(t *testing.T, err error, errorType string) *provider.APICallError {
	t.Helper()

	var apiErr *provider.APICallError
	require.ErrorAs(t, err, &apiErr)
	require.NotEmpty(t, apiErr.Data)

	var envelope struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(apiErr.Data, &envelope))
	assert.Equal(t, errorType, envelope.Error.Type)
	return apiErr
}

func TestDoStream_ErrorFrames(t *testing.T) {
	const errorFrame = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	start, textStart, textDelta, textEnd, delta, stop := transportEvents[0], transportEvents[1], transportEvents[2], transportEvents[3], transportEvents[4], transportEvents[5]

	for _, tc := range []struct {
		name         string
		events       []string
		wantCallErr  bool
		wantDecode   bool
		wantFatal    bool
		wantTypes    []provider.StreamPartType
		wantFinishes int
	}{
		{
			name:         "error between delta and stop keeps reading and finishes",
			events:       []string{start, textStart, textDelta, textEnd, delta, errorFrame, stop},
			wantTypes:    []provider.StreamPartType{provider.PartStreamStart, provider.PartResponseMeta, provider.PartCustom, provider.PartTextStart, provider.PartTextDelta, provider.PartTextEnd, provider.PartError, provider.PartFinish},
			wantFinishes: 1,
		},
		{
			name:      "error without stop produces no finish",
			events:    []string{start, textStart, textDelta, textEnd, delta, errorFrame},
			wantTypes: []provider.StreamPartType{provider.PartStreamStart, provider.PartResponseMeta, provider.PartCustom, provider.PartTextStart, provider.PartTextDelta, provider.PartTextEnd, provider.PartError},
		},
		{
			name:        "error as the first frame fails the call",
			events:      []string{errorFrame, start, stop},
			wantCallErr: true,
		},
		{
			name:       "malformed first event fails setup without provider classification",
			events:     []string{`not JSON`, start, stop},
			wantDecode: true,
		},
		{
			name:      "undecodable frame after an error frame stays terminal",
			events:    []string{start, errorFrame, `not JSON`, stop},
			wantTypes: []provider.StreamPartType{provider.PartStreamStart, provider.PartResponseMeta, provider.PartCustom, provider.PartError, provider.PartError},
			wantFatal: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = io.NopCloser(strings.NewReader(transportSSE(tc.events)))
				return response, nil
			})}
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(client)))

			result, err := model.DoStream(t.Context(), provider.CallOptions{})
			if tc.wantCallErr {
				var apiErr *provider.APICallError
				require.ErrorAs(t, err, &apiErr)
				assert.Nil(t, apiErr.Stream)
				return
			}
			if tc.wantDecode {
				var apiErr *provider.APICallError
				require.ErrorContains(t, err, "decoding stream event")
				assert.NotErrorAs(t, err, &apiErr)
				assert.Nil(t, result)
				return
			}
			require.NoError(t, err)
			var types []provider.StreamPartType
			fatal := false
			finishes := 0
			for part := range result.Stream {
				types = append(types, part.Type)
				if part.Type == provider.PartFinish {
					finishes++
				}
				if part.Disposition == provider.StreamFatalFailure {
					require.NotNil(t, part.APICallError.Stream)
					assert.Equal(t, provider.StreamErrorDecode, part.APICallError.Stream.Origin)
					fatal = true
				}
			}
			assert.Equal(t, tc.wantTypes, types)
			assert.Equal(t, tc.wantFinishes, finishes)
			assert.Equal(t, tc.wantFatal, fatal)
		})
	}
}

func TestStreamText_TruncatedAfterMessageDelta(t *testing.T) {
	for _, tc := range []struct {
		name       string
		events     []string
		wantFinish provider.UnifiedFinishReason
	}{
		{name: "complete stream", events: transportEvents, wantFinish: provider.FinishReasonStop},
		{name: "ends after message_delta", events: transportEvents[:5], wantFinish: provider.FinishReasonInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = io.NopCloser(strings.NewReader(transportSSE(tc.events)))
				return response, nil
			})}
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(client)))

			result := aisdk.StreamText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hello")))
			for range result.FullStream() {
			}

			require.NoError(t, result.Err())
			require.Len(t, result.Steps(), 1)
			assert.Equal(t, tc.wantFinish, result.Steps()[0].FinishReason.Unified)
			assert.Equal(t, "hello", result.Text())
		})
	}
}

func TestDoStream_InterruptedFinish(t *testing.T) {
	messageStart := func(id, content string) string {
		return fmt.Sprintf(`{"type":"message_start","message":{"id":%q,"type":"message","role":"assistant","model":"claude-sonnet-4-6","content":%s,"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`, id, content)
	}
	blockStart := func(block string) string {
		return fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":%s}`, block)
	}
	blockDelta := func(delta string) string {
		return fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":%s}`, delta)
	}
	const (
		textBlock  = `{"type":"text","text":""}`
		toolBlock  = `{"type":"tool_use","id":"tool-1","name":"test-tool","input":{}}`
		blockStop  = `{"type":"content_block_stop","index":0}`
		endTurn    = `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":3}}`
		stop       = `{"type":"message_stop"}`
		errorFrame = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	)
	completed := []string{messageStart("msg-previous", "[]"), blockStart(textBlock), blockDelta(`{"type":"text_delta","text":"Previous"}`), blockStop, endTurn, stop}
	stopFinish := provider.FinishReason{Unified: provider.FinishReasonStop, Raw: "end_turn"}
	interrupted := provider.FinishReason{Unified: provider.FinishReasonInterrupted}

	for _, tc := range []struct {
		name   string
		events []string
		want   []provider.FinishReason
	}{
		{name: "metadata only", events: []string{messageStart("msg", "[]")}},
		{name: "empty text", events: []string{messageStart("msg", "[]"), blockStart(textBlock), blockDelta(`{"type":"text_delta","text":""}`)}},
		{name: "empty reasoning", events: []string{messageStart("msg", "[]"), blockStart(`{"type":"thinking","thinking":""}`), blockDelta(`{"type":"thinking_delta","thinking":""}`)}},
		{name: "empty tool input", events: []string{messageStart("msg", "[]"), blockStart(toolBlock), blockDelta(`{"type":"input_json_delta","partial_json":""}`)}},
		{name: "later message without output", events: append(append([]string{}, completed...), messageStart("msg-current", "[]")), want: []provider.FinishReason{stopFinish}},
		{name: "partial text", events: []string{messageStart("msg", "[]"), blockStart(textBlock), blockDelta(`{"type":"text_delta","text":"Partial"}`)}, want: []provider.FinishReason{interrupted}},
		{name: "partial reasoning", events: []string{messageStart("msg", "[]"), blockStart(`{"type":"thinking","thinking":""}`), blockDelta(`{"type":"thinking_delta","thinking":"Thinking"}`)}, want: []provider.FinishReason{interrupted}},
		{name: "partial tool input", events: []string{messageStart("msg", "[]"), blockStart(toolBlock), blockDelta(`{"type":"input_json_delta","partial_json":"{"}`)}, want: []provider.FinishReason{interrupted}},
		{name: "prepopulated tool call", events: []string{messageStart("msg", "["+toolBlock+"]")}, want: []provider.FinishReason{interrupted}},
		{name: "partial later message", events: append(append([]string{}, completed...), messageStart("msg-current", "[]"), blockStart(textBlock), blockDelta(`{"type":"text_delta","text":"Partial"}`)), want: []provider.FinishReason{stopFinish, interrupted}},
		{name: "error after partial output", events: []string{messageStart("msg", "[]"), blockStart(textBlock), blockDelta(`{"type":"text_delta","text":"Partial"}`), errorFrame}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				response := transportResponse(r, true)
				response.Body = io.NopCloser(strings.NewReader(transportSSE(tc.events)))
				return response, nil
			})}
			model := New("test-key", "claude-sonnet-4-6", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(client)))

			result, err := model.DoStream(t.Context(), provider.CallOptions{})
			require.NoError(t, err)
			var finishes []provider.StreamPart
			for part := range result.Stream {
				if part.Type == provider.PartFinish {
					finishes = append(finishes, part)
				}
			}
			var reasons []provider.FinishReason
			for _, finish := range finishes {
				reasons = append(reasons, *finish.FinishReason)
			}
			assert.Equal(t, tc.want, reasons)
			switch {
			case len(finishes) == 2:
				assert.Equal(t, finishes[0].Usage, finishes[1].Usage)
				assert.Equal(t, finishes[0].ProviderMetadata, finishes[1].ProviderMetadata)
			case len(finishes) == 1 && finishes[0].FinishReason.Unified == provider.FinishReasonInterrupted:
				assert.Equal(t, &provider.Usage{}, finishes[0].Usage)
				assert.Nil(t, finishes[0].ProviderMetadata)
			}
		})
	}
}
