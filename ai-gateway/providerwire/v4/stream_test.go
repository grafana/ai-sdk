package v4

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func streamRequest(body string) *http.Request {
	req := validRequest(body)
	req.Header.Set(HeaderStreaming, "true")
	return req
}

func makeStream(parts ...provider.StreamPart) <-chan provider.StreamPart {
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return stream
}

func requireStreamBodyMatchesSchema(t *testing.T, body string) {
	t.Helper()
	compiled := compileWireSchema(t, streamEventSchemaJSON)
	frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
	require.NotEmpty(t, frames)
	for _, frame := range frames {
		require.True(t, strings.HasPrefix(frame, "data: "), frame)
		payload := strings.TrimPrefix(frame, "data: ")
		require.NoError(t, compiled.Validate(json.RawMessage(payload)), payload)
	}
}

func finishPart() provider.StreamPart {
	return provider.StreamPart{
		Type:         provider.PartFinish,
		Usage:        &provider.Usage{},
		FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop},
	}
}

func TestStreamFrameEncoding(t *testing.T) {
	t.Run("canonical fallbacks", func(t *testing.T) {
		start, ok := encodeStreamFrame(streamEvent{typeName: provider.PartStreamStart})
		require.True(t, ok)
		assert.Equal(t, canonicalEmptyStartFrame, start)
		for _, tc := range []struct {
			value safeError
			frame []byte
		}{
			{value: safeError{category: safeRateLimit}, frame: canonicalRateLimitStreamErrorFrame},
			{value: safeError{category: safeOverload}, frame: canonicalOverloadStreamErrorFrame},
			{value: safeError{category: safeFailedDependency}, frame: canonicalDependencyStreamErrorFrame},
			{value: safeError{category: safeUpstream}, frame: canonicalUpstreamStreamErrorFrame},
			{value: safeError{category: safeTimeout}, frame: canonicalTimeoutStreamErrorFrame},
			{value: safeError{category: safeCancellation}, frame: canonicalCancellationStreamErrorFrame},
			{value: safeError{category: safeInternal}, frame: canonicalInternalStreamErrorFrame},
		} {
			assert.Equal(t, tc.frame, encodeStreamError(tc.value, nil, nil))
		}
	})

	t.Run("invalid utf8 and unsupported event fail before output", func(t *testing.T) {
		invalid := string([]byte{0xff})
		_, ok := encodeStreamFrame(streamEvent{typeName: provider.PartTextDelta, id: "a", delta: invalid})
		assert.False(t, ok)
		_, ok = encodeStreamFrame(streamEvent{typeName: provider.PartCustom})
		assert.False(t, ok)
	})

	t.Run("large string is encoded whole", func(t *testing.T) {
		frame, ok := encodeStreamFrame(streamEvent{
			typeName: provider.PartTextDelta,
			id:       "a",
			delta:    strings.Repeat("x", 2<<20),
		})
		require.True(t, ok)
		assert.Greater(t, len(frame), 2<<20)
	})

	t.Run("normalized warnings preserve required values", func(t *testing.T) {
		warnings, err := mapWarnings([]provider.Warning{
			{Type: provider.WarnUnsupported, Feature: "secret", Details: "secret"},
			{Type: provider.WarnCompatibility, Feature: "secret", Details: "secret"},
			{Type: provider.WarnDeprecated, Setting: "secret", Message: "secret"},
			{Type: provider.WarnOther, Message: "secret"},
		})
		require.NoError(t, err)
		frame, ok := encodeStreamFrame(streamEvent{typeName: provider.PartStreamStart, warnings: warnings})
		require.True(t, ok)
		assert.JSONEq(t, `{"type":"stream-start","warnings":[{"type":"unsupported","feature":"secret","details":"secret"},{"type":"compatibility","feature":"secret","details":"secret"},{"type":"deprecated","setting":"secret","message":"secret"},{"type":"other","message":"secret"}]}`, strings.TrimSuffix(strings.TrimPrefix(string(frame), "data: "), "\n\n"))
	})
}

func TestStreamingRuntimeLargeFrames(t *testing.T) {
	delta := strings.Repeat("x", 2<<20)
	harness := newRuntimeHarness(t, testLimits())
	harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: makeStream(
			provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: delta},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
			finishPart(),
		)}, nil
	}
	body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
	assert.Contains(t, body, `{"type":"text-delta","id":"a","delta":"`+delta+`"}`)
	assert.Contains(t, body, `"type":"finish"`)
	assert.NotContains(t, body, `"code":"internal_error"`)
}

func TestStreamingRuntimeHappyPathPrivacyAndOrder(t *testing.T) {
	total := 3
	timestamp := time.Date(2026, 8, 23, 1, 2, 3, 456000000, time.FixedZone("private-zone", 2*60*60))
	parts := []provider.StreamPart{
		{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: provider.WarnOther, Message: "ordinary token-looking text backend=native-model"}}},
		{Type: provider.PartResponseMeta, ResponseID: "response-id", ModelID: "backend-private", Provider: "private-provider", Timestamp: timestamp, ResponseHeaders: map[string]string{"Authorization": "secret"}, ProviderMetadata: provider.ProviderMetadata{"private": json.RawMessage(`{"secret":true}`)}},
		{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: http.StatusTooManyRequests, Message: "private error", URL: "https://private.invalid", ResponseBody: "secret"})},
		{Type: provider.PartTextStart, ID: "text-1", ProviderMetadata: provider.ProviderMetadata{"private": json.RawMessage(`{"secret":true}`)}},
		{Type: provider.PartTextDelta, ID: "text-1", Delta: ""},
		{Type: provider.PartError, APICallError: nil},
		{Type: provider.PartTextDelta, ID: "text-1", Delta: "hello"},
		{Type: provider.PartTextEnd, ID: "text-1"},
		{Type: provider.PartFinish, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: &total}, Raw: json.RawMessage(`{"native_usage":true}`)}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}},
	}
	harness := newRuntimeHarness(t, testLimits())
	harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{
			Stream:   makeStream(parts...),
			Request:  &provider.RequestMetadata{Body: json.RawMessage(`{"secret":"request"}`)},
			Response: &provider.ResponseHeaders{Headers: map[string]string{"Authorization": "secret"}},
		}, nil
	}
	response := harness.serve(streamRequest(`{"prompt":[]} `))
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache, no-transform", response.Header().Get("Cache-Control"))
	body := response.Body.String()
	requireStreamBodyMatchesSchema(t, body)
	expected := []string{
		`{"type":"stream-start","warnings":[{"type":"other","message":"ordinary token-looking text backend=native-model"}]}`,
		`{"type":"response-metadata","id":"response-id","modelId":"backend-private","timestamp":"2026-08-22T23:02:03.456Z"}`,
		`{"type":"error","error":{"message":"rate limit exceeded","type":"rate_limit_exceeded","param":null,"code":"rate_limit_exceeded","statusCode":429,"retryable":true,"data":{"nativeError":{"statusCode":429}}}}`,
		`{"type":"text-start","id":"text-1","providerMetadata":{"private":{"secret":true}}}`,
		`{"type":"text-delta","id":"text-1","delta":""}`,
		`{"type":"error","error":{"message":"internal error","type":"internal_server_error","param":null,"code":"internal_error","statusCode":500,"retryable":true}}`,
		`{"type":"text-delta","id":"text-1","delta":"hello"}`,
		`{"type":"text-end","id":"text-1"}`,
		`{"type":"finish","usage":{"inputTokens":{"total":3},"outputTokens":{},"raw":{"native_usage":true}},"finishReason":{"unified":"stop"}}`,
	}
	position := 0
	for _, payload := range expected {
		frame := "data: " + payload + "\n\n"
		next := strings.Index(body[position:], frame)
		require.NotEqual(t, -1, next, frame)
		position += next + len(frame)
	}
	assert.Equal(t, position, len(body))
	for _, private := range []string{"credential", "private-model", "private-provider", "private.invalid", "Authorization", "request"} {
		assert.NotContains(t, body, private)
	}
	assert.NotContains(t, body, "event:")
	assert.NotContains(t, body, "[DONE]")
	generate, stream := harness.model.invocationCounts()
	assert.Zero(t, generate)
	assert.Equal(t, 1, stream)
}

func TestStreamingRuntimeStartNormalization(t *testing.T) {
	t.Run("provider start is consumed exactly once", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(
				provider.StreamPart{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: provider.WarnDeprecated, Setting: "private", Message: "private"}}},
				finishPart(),
			)}, nil
		}
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		assert.Equal(t, 1, strings.Count(response.Body.String(), `"type":"stream-start"`))
		assert.Contains(t, response.Body.String(), `"setting":"private","message":"private"`)
	})

	t.Run("omitted start inserts empty start before first part", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(finishPart())}, nil
		}
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		assert.True(t, strings.HasPrefix(response.Body.String(), string(canonicalEmptyStartFrame)))
		assert.Contains(t, response.Body.String(), `"type":"finish"`)
	})

	t.Run("late duplicate and unknown warnings fail while many warnings succeed", func(t *testing.T) {
		tests := []struct {
			name  string
			parts []provider.StreamPart
		}{
			{name: "late", parts: []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}, {Type: provider.PartStreamStart}}},
			{name: "duplicate", parts: []provider.StreamPart{{Type: provider.PartStreamStart}, {Type: provider.PartStreamStart}}},
			{name: "unknown warning", parts: []provider.StreamPart{{Type: provider.PartStreamStart, Warnings: []provider.Warning{{Type: provider.WarningType("future")}}}}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				harness := newRuntimeHarness(t, testLimits())
				harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: makeStream(tc.parts...)}, nil
				}
				response := harness.serve(streamRequest(`{"prompt":[]}`))
				assert.Equal(t, 1, strings.Count(response.Body.String(), `"type":"stream-start"`))
				assert.Equal(t, 1, strings.Count(response.Body.String(), `"code":"internal_error"`))
			})
		}

		warnings := make([]provider.Warning, 100_001)
		for i := range warnings {
			warnings[i].Type = provider.WarnOther
		}
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(provider.StreamPart{Type: provider.PartStreamStart, Warnings: warnings}, finishPart())}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Equal(t, 100_001, strings.Count(body, `{"type":"other","message":""}`))
		assert.Contains(t, body, `"type":"finish"`)
		assert.NotContains(t, body, `"code":"internal_error"`)
	})
}

func TestStreamingRuntimeTextStateAndUnsupportedParts(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	tests := []struct {
		name  string
		parts []provider.StreamPart
	}{
		{name: "metadata then close", parts: []provider.StreamPart{{Type: provider.PartResponseMeta}}},
		{name: "negative timestamp year", parts: []provider.StreamPart{{Type: provider.PartResponseMeta, Timestamp: time.Date(-1, time.January, 1, 0, 0, 0, 0, time.UTC)}}},
		{name: "five digit timestamp year", parts: []provider.StreamPart{{Type: provider.PartResponseMeta, Timestamp: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC)}}},
		{name: "empty id", parts: []provider.StreamPart{{Type: provider.PartTextStart}}},
		{name: "invalid id", parts: []provider.StreamPart{{Type: provider.PartTextStart, ID: invalidUTF8}}},
		{name: "delta for a retired block", parts: []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}, {Type: provider.PartTextStart, ID: "b"}, {Type: provider.PartTextDelta, ID: "a"}}},
		{name: "mismatched delta", parts: []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}, {Type: provider.PartTextDelta, ID: "b"}}},
		{name: "end without start", parts: []provider.StreamPart{{Type: provider.PartTextEnd, ID: "a"}}},
		{name: "reused id", parts: []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}, {Type: provider.PartTextEnd, ID: "a"}, {Type: provider.PartTextStart, ID: "a"}}},
		{name: "reasoning delta without start", parts: []provider.StreamPart{{Type: provider.PartReasoningDelta, ID: "private"}}},
		{name: "tool", parts: []provider.StreamPart{{Type: provider.PartToolCall, ToolName: "private"}}},
		{name: "file", parts: []provider.StreamPart{{Type: provider.PartFile, Filename: "private"}}},
		{name: "source", parts: []provider.StreamPart{{Type: provider.PartSource, Title: "private"}}},
		{name: "custom with undotted kind", parts: []provider.StreamPart{{Type: provider.PartCustom, Kind: "private"}}},
		{name: "custom with empty kind", parts: []provider.StreamPart{{Type: provider.PartCustom}}},
		{name: "custom with invalid UTF-8 kind", parts: []provider.StreamPart{{Type: provider.PartCustom, Kind: "private." + invalidUTF8}}},
		{name: "approval", parts: []provider.StreamPart{{Type: provider.PartToolApprovalRequest, ApprovalID: "private"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			harness := newRuntimeHarness(t, testLimits())
			harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: makeStream(tc.parts...)}, nil
			}
			response := harness.serve(streamRequest(`{"prompt":[]}`))
			assert.Equal(t, http.StatusOK, response.Code)
			assert.Equal(t, 1, strings.Count(response.Body.String(), `"code":"internal_error"`))
			assert.NotContains(t, response.Body.String(), "private")
			assert.NotContains(t, response.Body.String(), `"type":"finish"`)
		})
	}

	t.Run("repeated and late metadata open segments", func(t *testing.T) {
		for name, parts := range map[string][]provider.StreamPart{
			"duplicate metadata": {{Type: provider.PartResponseMeta}, {Type: provider.PartResponseMeta}, finishPart()},
			"late metadata":      {{Type: provider.PartTextStart, ID: "a"}, {Type: provider.PartTextEnd, ID: "a"}, {Type: provider.PartResponseMeta}, finishPart()},
		} {
			t.Run(name, func(t *testing.T) {
				harness := newRuntimeHarness(t, testLimits())
				harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: makeStream(parts...)}, nil
				}
				body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
				requireStreamBodyMatchesSchema(t, body)
				assert.NotContains(t, body, `"type":"error"`)
				assert.Contains(t, body, `"type":"response-metadata"`)
				assert.Contains(t, body, `"type":"finish"`)
			})
		}
	})

	t.Run("metadata accepts RFC3339 year boundaries", func(t *testing.T) {
		for _, year := range []int{0, 9999} {
			harness := newRuntimeHarness(t, testLimits())
			harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: makeStream(
					provider.StreamPart{Type: provider.PartResponseMeta, Timestamp: time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)},
					finishPart(),
				)}, nil
			}
			response := harness.serve(streamRequest(`{"prompt":[]}`))
			body := response.Body.String()
			requireStreamBodyMatchesSchema(t, body)
			assert.Contains(t, body, fmt.Sprintf(`"timestamp":"%04d-01-01T00:00:00Z"`, year))
			assert.Contains(t, body, `"type":"finish"`)
		}
	})

	t.Run("sequential blocks preserve empty deltas", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(
				provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
				provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: ""},
				provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
				provider.StreamPart{Type: provider.PartTextStart, ID: "b"},
				provider.StreamPart{Type: provider.PartTextEnd, ID: "b"},
				finishPart(),
			)}, nil
		}
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		assert.Contains(t, response.Body.String(), `"delta":""`)
		assert.Contains(t, response.Body.String(), `"id":"b"`)
		assert.Contains(t, response.Body.String(), `"type":"finish"`)
	})
}

func TestStreamingRuntimePartVolumeAndTerminalAuthority(t *testing.T) {
	t.Run("more than 100,000 provider parts are all represented", func(t *testing.T) {
		const count = 100_001
		stream := make(chan provider.StreamPart, count+3)
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "a"}
		for range count {
			stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "x"}
		}
		stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "a"}
		stream <- finishPart()
		close(stream)
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: stream}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Equal(t, count, strings.Count(body, `"type":"text-delta"`))
		assert.Contains(t, body, `"type":"finish"`)
		assert.NotContains(t, body, `"code":"internal_error"`)
	})

	t.Run("content after finish fails without waiting for close", func(t *testing.T) {
		stream := make(chan provider.StreamPart, 2)
		stream <- finishPart()
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "post-finish-private"}
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: stream}, nil
		}
		start := time.Now()
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		assert.Less(t, time.Since(start), 500*time.Millisecond)
		finish := "data: {\"type\":\"finish\",\"usage\":{\"inputTokens\":{},\"outputTokens\":{}},\"finishReason\":{\"unified\":\"stop\"}}\n\n"
		assert.True(t, strings.HasSuffix(response.Body.String(), finish+string(canonicalInternalStreamErrorFrame)))
		assert.NotContains(t, response.Body.String(), "post-finish-private")
	})
}

func TestStreamingRuntimeProviderErrorsAndFinishValidation(t *testing.T) {
	t.Run("provider errors remain ordered and non-terminal", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(
				provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: "private"})},
				provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
				provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 400, Message: "private"})},
				provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "ok"},
				provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
				finishPart(),
			)}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		first := strings.Index(body, `"code":"overloaded"`)
		second := strings.Index(body, `"code":"failed_dependency"`)
		text := strings.Index(body, `"delta":"ok"`)
		require.GreaterOrEqual(t, first, 0)
		assert.Greater(t, second, first)
		assert.Greater(t, text, second)
		assert.Contains(t, body, `"type":"finish"`)
	})

	t.Run("api error status and wrapped transport are classified safely", func(t *testing.T) {
		tests := []struct {
			name      string
			apiError  *provider.APICallError
			wantError string
		}{
			{
				name:      "invalid http status is internal",
				apiError:  provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 700, Message: "ordinary native message", Cause: context.Canceled}),
				wantError: `"error":{"message":"internal error","type":"internal_server_error","param":null,"code":"internal_error","statusCode":500,"retryable":true}`,
			},
			{
				name:      "no status timeout cause is timeout",
				apiError:  provider.NewAPICallError(provider.APICallErrorOptions{Message: "ordinary native message", Cause: testNetError{timeout: true}}),
				wantError: `"error":{"message":"request timed out","type":"internal_server_error","param":null,"code":"timeout","statusCode":504,"retryable":true}`,
			},
			{
				name:      "no status dns cause is upstream",
				apiError:  provider.NewAPICallError(provider.APICallErrorOptions{Message: "ordinary native message", Cause: &net.DNSError{Name: "private.internal", Err: "no such host"}}),
				wantError: `"error":{"message":"upstream failure","type":"internal_server_error","param":null,"code":"upstream_error","statusCode":502,"retryable":true}`,
			},
			{
				name:      "no status plain cause is provider stream",
				apiError:  provider.NewAPICallError(provider.APICallErrorOptions{Message: "ordinary native message", Cause: errors.New("ordinary native cause")}),
				wantError: `"error":{"message":"provider stream error","type":"internal_server_error","param":null,"code":"provider_error","retryable":false}`,
			},
			{
				name:      "valid http 200 error remains upstream",
				apiError:  provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: http.StatusOK, Message: "ordinary native message", Cause: context.DeadlineExceeded}),
				wantError: `"error":{"message":"upstream failure","type":"internal_server_error","param":null,"code":"upstream_error","statusCode":502,"retryable":true}`,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				harness := newRuntimeHarness(t, testLimits())
				harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: makeStream(
						provider.StreamPart{Type: provider.PartError, APICallError: tc.apiError},
						finishPart(),
					)}, nil
				}
				body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
				assert.Contains(t, body, strings.TrimSuffix(tc.wantError, "}"))
				assert.Contains(t, body, `"nativeError":{"message":"ordinary native message"`)
				assert.Equal(t, 1, strings.Count(body, `"type":"error"`))
				assert.Contains(t, body, `"type":"finish"`)
				assert.NotContains(t, body, "private")
			})
		}
	})

	t.Run("interrupted finish is forwarded", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		interrupted := finishPart()
		interrupted.FinishReason = &provider.FinishReason{Unified: provider.FinishReasonInterrupted}
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(interrupted)}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Contains(t, body, `"finishReason":{"unified":"interrupted"}`)
		assert.NotContains(t, body, `"type":"error"`)
		requireStreamBodyMatchesSchema(t, body)
	})

	negative := -1
	tooLarge := maxJavaScriptSafeInteger + 1
	invalidUTF8 := string([]byte{0xff})
	tests := []struct {
		name   string
		finish provider.StreamPart
		prefix []provider.StreamPart
	}{
		{name: "nil usage", finish: provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}},
		{name: "nil reason", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}}},
		{name: "unknown reason", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.UnifiedFinishReason("future")}}},
		{name: "invalid raw reason", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop, Raw: invalidUTF8}}},
		{name: "negative usage", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{InputTokens: provider.InputTokenUsage{Total: &negative}}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}},
		{name: "unsafe usage", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: &tooLarge}}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}},
		{name: "finish warnings", finish: provider.StreamPart{Type: provider.PartFinish, Usage: &provider.Usage{}, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}, Warnings: []provider.Warning{{Type: provider.WarnOther}}}},
		{name: "active block", prefix: []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}}, finish: finishPart()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			harness := newRuntimeHarness(t, testLimits())
			parts := append(append([]provider.StreamPart{}, tc.prefix...), tc.finish)
			harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: makeStream(parts...)}, nil
			}
			body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
			assert.NotContains(t, body, `"type":"finish"`)
			assert.Equal(t, 1, strings.Count(body, `"code":"internal_error"`))
		})
	}

	t.Run("premature eof is terminal without synthetic finish or block end", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(provider.StreamPart{Type: provider.PartTextStart, ID: "a"})}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Equal(t, 1, strings.Count(body, `"code":"internal_error"`))
		assert.NotContains(t, body, `"type":"text-end"`)
		assert.NotContains(t, body, `"type":"finish"`)
	})

	t.Run("provider close right after a provider error ends cleanly", func(t *testing.T) {
		statusLess := provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "ordinary native message"})}
		rateLimited := provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: http.StatusTooManyRequests, Message: "ordinary native message"})}
		toolStart := provider.StreamPart{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup"}
		raw := provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"native":true}`)}
		duplicateKeyRaw := provider.StreamPart{Type: provider.PartRaw, RawValue: json.RawMessage(`{"a":1,"a":2}`)}
		for _, tc := range []struct {
			name       string
			includeRaw bool
			parts      []provider.StreamPart
			types      []string
			codes      []string
		}{
			{"open tool input then error", false, []provider.StreamPart{toolStart, statusLess}, []string{"stream-start", "tool-input-start", "error"}, []string{"provider_error"}},
			{"error as first part", false, []provider.StreamPart{statusLess}, []string{"stream-start", "error"}, []string{"provider_error"}},
			{"status-bearing error", false, []provider.StreamPart{rateLimited}, []string{"stream-start", "error"}, []string{"rate_limit_exceeded"}},
			{"nil api error", false, []provider.StreamPart{{Type: provider.PartError}}, []string{"stream-start", "error"}, []string{"internal_error"}},
			{"unrequested raw after error", false, []provider.StreamPart{statusLess, raw}, []string{"stream-start", "error"}, []string{"provider_error"}},
			{"unusable requested raw after error", true, []provider.StreamPart{statusLess, duplicateKeyRaw}, []string{"stream-start", "error"}, []string{"provider_error"}},
			{"requested raw after error", true, []provider.StreamPart{statusLess, raw}, []string{"stream-start", "error", "raw"}, []string{"provider_error"}},
			{"error in a new segment", false, []provider.StreamPart{finishPart(), {Type: provider.PartResponseMeta}, statusLess}, []string{"stream-start", "finish", "response-metadata", "error"}, []string{"provider_error"}},
			{"content after error", false, []provider.StreamPart{statusLess, {Type: provider.PartTextStart, ID: "a"}}, []string{"stream-start", "error", "text-start", "error"}, []string{"provider_error", "internal_error"}},
			{"no error", false, []provider.StreamPart{{Type: provider.PartTextStart, ID: "a"}}, []string{"stream-start", "text-start", "error"}, []string{"internal_error"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				body := serveSegmentParts(t, tc.includeRaw, tc.parts...)
				assert.Equal(t, tc.types, segmentFrameTypes(t, body))
				assert.Equal(t, tc.codes, segmentErrorCodes(t, body))
			})
		}
	})

	t.Run("idle timeout after a provider error keeps the timeout document", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 25 * time.Millisecond
		harness := newRuntimeHarness(t, limits)
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			stream := make(chan provider.StreamPart)
			go func() {
				defer close(stream)
				stream <- provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "ordinary native message"})}
				<-ctx.Done()
			}()
			return &provider.StreamResult{Stream: stream}, nil
		}
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Equal(t, []string{"stream-start", "error", "error"}, segmentFrameTypes(t, body))
		assert.Equal(t, []string{"provider_error", "timeout"}, segmentErrorCodes(t, body))
	})
}

func TestStreamingSetupAndCleanup(t *testing.T) {
	t.Run("setup failures stay json", func(t *testing.T) {
		tests := []struct {
			name   string
			stream func(context.Context, provider.CallOptions) (*provider.StreamResult, error)
			status int
		}{
			{name: "provider error", stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return nil, provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 429})
			}, status: 429},
			{name: "panic", stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { panic("private") }, status: 500},
			{name: "nil nil", stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return nil, nil }, status: 500},
			{name: "nil channel", stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{}, nil
			}, status: 500},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				harness := newRuntimeHarness(t, testLimits())
				harness.model.stream = tc.stream
				response := harness.serve(streamRequest(`{"prompt":[]}`))
				assert.Equal(t, tc.status, response.Code)
				assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
				assert.NotContains(t, response.Body.String(), "private")
			})
		}
	})

	t.Run("cancellation after claim remains sse without a first part", func(t *testing.T) {
		stream := make(chan provider.StreamPart)
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: stream}, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		committed := make(chan struct{})
		writer := &responseWriterProbe{onFlush: func(call int) {
			if call == 1 {
				close(committed)
			}
		}}
		done := make(chan struct{})
		go func() {
			harness.handler.ServeHTTP(writer, streamRequest(`{"prompt":[]}`).WithContext(ctx))
			close(done)
		}()
		select {
		case <-committed:
		case <-time.After(time.Second):
			t.Fatal("stream was not committed")
		}
		cancel()
		<-done
		assert.Equal(t, http.StatusOK, writer.status)
		assert.True(t, strings.HasPrefix(writer.body.String(), string(canonicalEmptyStartFrame)))
		assert.Contains(t, writer.body.String(), `"code":"canceled"`)
	})

	t.Run("result plus error starts asynchronous drain before json return", func(t *testing.T) {
		limits := testLimits()
		limits.StreamDrainDuration = time.Second
		stream := make(chan provider.StreamPart)
		drained := make(chan struct{})
		go func() {
			stream <- provider.StreamPart{Type: provider.PartRaw}
			close(drained)
			close(stream)
		}()
		canceled := make(chan struct{})
		harness := newRuntimeHarness(t, limits)
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			go func() { <-ctx.Done(); close(canceled) }()
			return &provider.StreamResult{Stream: stream}, errors.New("private")
		}
		start := time.Now()
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		assert.Less(t, time.Since(start), 500*time.Millisecond)
		assert.Equal(t, http.StatusInternalServerError, response.Code)
		select {
		case <-canceled:
		case <-time.After(time.Second):
			t.Fatal("provider context was not canceled")
		}
		select {
		case <-drained:
		case <-time.After(time.Second):
			t.Fatal("result-plus-error stream was not drained")
		}
	})

	t.Run("cancellation cleans up a late stream", func(t *testing.T) {
		lateStream := make(chan provider.StreamPart)
		drained := make(chan struct{})
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			<-ctx.Done()
			go func() {
				lateStream <- provider.StreamPart{Type: provider.PartRaw}
				close(drained)
				close(lateStream)
			}()
			return &provider.StreamResult{Stream: lateStream}, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan *runtimeResponse, 1)
		go func() {
			response := harness.serve(streamRequest(`{"prompt":[]}`).WithContext(ctx))
			done <- &runtimeResponse{code: response.Code, body: response.Body.String()}
		}()
		require.Eventually(t, func() bool {
			_, stream := harness.model.invocationCounts()
			return stream == 1
		}, time.Second, time.Millisecond)
		cancel()
		result := <-done
		assert.Equal(t, 499, result.code)
		select {
		case <-drained:
		case <-time.After(time.Second):
			t.Fatal("late stream was not drained")
		}
	})
}

type runtimeResponse struct {
	code int
	body string
}

type responseWriterProbe struct {
	header       http.Header
	status       int
	writes       int
	body         strings.Builder
	shortWrite   bool
	writeErr     error
	panicWrite   bool
	onWrite      func()
	flushErrors  []error
	flushCalls   int
	onFlush      func(int)
	panicFlushAt int
}

func (w *responseWriterProbe) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *responseWriterProbe) WriteHeader(status int) { w.status = status }

func (w *responseWriterProbe) Write(data []byte) (int, error) {
	w.writes++
	if w.onWrite != nil {
		w.onWrite()
	}
	if w.panicWrite {
		panic("private writer panic")
	}
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	if w.shortWrite {
		return len(data) - 1, nil
	}
	return w.body.Write(data)
}

func (w *responseWriterProbe) FlushError() error {
	w.flushCalls++
	if w.onFlush != nil {
		w.onFlush(w.flushCalls)
	}
	if w.panicFlushAt == w.flushCalls {
		panic("private flush panic")
	}
	if len(w.flushErrors) >= w.flushCalls {
		return w.flushErrors[w.flushCalls-1]
	}
	return nil
}

func TestStreamingWriterAndFlushBehavior(t *testing.T) {
	t.Run("direct and wrapped unsupported flushes are tolerated", func(t *testing.T) {
		for _, err := range []error{http.ErrNotSupported, fmt.Errorf("wrapped: %w", http.ErrNotSupported)} {
			writer := &responseWriterProbe{flushErrors: []error{err, err}}
			assert.True(t, commitStreamResponse(writer))
			assert.True(t, writeCompleteStreamFrame(writer, canonicalEmptyStartFrame))
			assert.Equal(t, 2, writer.flushCalls)
			assert.Equal(t, 1, writer.writes)
		}
	})

	t.Run("header flush failure and panic prevent frames", func(t *testing.T) {
		writers := []*responseWriterProbe{
			{flushErrors: []error{errors.New("private flush")}},
			{panicFlushAt: 1},
		}
		for _, writer := range writers {
			assert.False(t, commitStreamResponse(writer))
			assert.Zero(t, writer.writes)
		}
	})

	t.Run("handler flush failures cancel provider without a second write", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			flushErrors []error
			wantWrites  int
		}{
			{name: "header", flushErrors: []error{errors.New("private")}},
			{name: "frame", flushErrors: []error{nil, errors.New("private")}, wantWrites: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stream := make(chan provider.StreamPart, 1)
				stream <- finishPart()
				canceled := make(chan struct{})
				harness := newRuntimeHarness(t, testLimits())
				harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
					go func() { <-ctx.Done(); close(canceled) }()
					return &provider.StreamResult{Stream: stream}, nil
				}
				writer := &responseWriterProbe{flushErrors: tc.flushErrors}
				harness.handler.ServeHTTP(writer, streamRequest(`{"prompt":[]}`))
				assert.Equal(t, tc.wantWrites, writer.writes)
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatal("provider was not canceled after writer failure")
				}
			})
		}
	})

	t.Run("full write flushes and every writer failure stops without retry", func(t *testing.T) {
		full := &responseWriterProbe{}
		assert.True(t, writeCompleteStreamFrame(full, canonicalEmptyStartFrame))
		assert.Equal(t, 1, full.writes)
		assert.Equal(t, 1, full.flushCalls)
		for _, writer := range []*responseWriterProbe{
			{shortWrite: true},
			{writeErr: errors.New("private")},
			{panicWrite: true},
			{flushErrors: []error{errors.New("private")}},
			{panicFlushAt: 1},
		} {
			assert.False(t, writeCompleteStreamFrame(writer, canonicalEmptyStartFrame))
			assert.Equal(t, 1, writer.writes)
		}
	})
}

func TestStreamingTimeouts(t *testing.T) {
	endings := []struct {
		name   string
		end    func(*testing.T, *http.Request) *http.Request
		status int
		code   errorCode
	}{
		{name: "deadline", end: func(t *testing.T, r *http.Request) *http.Request {
			return withRequestDeadline(t, r, 25*time.Millisecond)
		}, status: http.StatusGatewayTimeout, code: codeTimeout},
		{name: "canceled", end: func(t *testing.T, r *http.Request) *http.Request {
			ctx, cancel := context.WithCancel(r.Context())
			time.AfterFunc(25*time.Millisecond, cancel)
			t.Cleanup(cancel)
			return r.WithContext(ctx)
		}, status: statusClientClosedRequest, code: codeCancellation},
	}

	for _, ending := range endings {
		t.Run("request "+ending.name+" cancels provider during setup before json", func(t *testing.T) {
			harness := newRuntimeHarness(t, testLimits())
			capturedContext := make(chan context.Context, 1)
			harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
				capturedContext <- ctx
				<-ctx.Done()
				return nil, ctx.Err()
			}
			canceledAtWrite := make(chan bool, 1)
			writer := &responseWriterProbe{onWrite: func() {
				canceledAtWrite <- (<-capturedContext).Err() != nil
			}}
			harness.handler.ServeHTTP(writer, ending.end(t, streamRequest(`{"prompt":[]}`)))
			assert.True(t, <-canceledAtWrite)
			assert.Equal(t, ending.status, writer.status)
		})
	}

	t.Run("accepted activity resets idle timeout", func(t *testing.T) {
		tests := []struct {
			name   string
			prefix []provider.StreamPart
			part   provider.StreamPart
		}{
			{name: "provider start", part: provider.StreamPart{Type: provider.PartStreamStart}},
			{name: "omitted start first part", part: provider.StreamPart{Type: provider.PartResponseMeta}},
			{name: "later provider part", prefix: []provider.StreamPart{{Type: provider.PartStreamStart}}, part: provider.StreamPart{Type: provider.PartError}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				limits := testLimits()
				limits.StreamIdleDuration = 500 * time.Millisecond
				harness := newRuntimeHarness(t, limits)
				stream := make(chan provider.StreamPart, 4)
				harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: stream}, nil
				}
				go func() {
					defer close(stream)
					for _, part := range tc.prefix {
						stream <- part
					}
					time.Sleep(300 * time.Millisecond)
					stream <- tc.part
					time.Sleep(300 * time.Millisecond)
					stream <- finishPart()
				}()
				body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
				assert.Contains(t, body, `"type":"finish"`)
				assert.NotContains(t, body, `"code":"timeout"`)
			})
		}
	})

	for _, ending := range endings {
		t.Run("request "+ending.name+" cancels an established provider before terminal frame", func(t *testing.T) {
			harness := newRuntimeHarness(t, testLimits())
			stream := make(chan provider.StreamPart)
			capturedContext := make(chan context.Context, 1)
			harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
				capturedContext <- ctx
				return &provider.StreamResult{Stream: stream}, nil
			}
			canceledAtWrite := make(chan bool, 2)
			writer := &responseWriterProbe{onWrite: func() {
				modelContext := <-capturedContext
				canceledAtWrite <- modelContext.Err() != nil
				capturedContext <- modelContext
			}}
			harness.handler.ServeHTTP(writer, ending.end(t, streamRequest(`{"prompt":[]}`)))
			assert.True(t, <-canceledAtWrite)
			assert.True(t, <-canceledAtWrite)
			assert.Equal(t, http.StatusOK, writer.status)
			assert.True(t, strings.HasPrefix(writer.body.String(), string(canonicalEmptyStartFrame)))
			assert.Contains(t, writer.body.String(), `"code":"`+string(ending.code)+`"`)
		})
	}

	t.Run("request without a deadline streams past the idle duration in total", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 100 * time.Millisecond
		harness := newRuntimeHarness(t, limits)
		stream := make(chan provider.StreamPart)
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			_, ok := ctx.Deadline()
			assert.False(t, ok)
			return &provider.StreamResult{Stream: stream}, nil
		}
		go func() {
			defer close(stream)
			stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "a"}
			for range 6 {
				time.Sleep(50 * time.Millisecond)
				stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "x"}
			}
			stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "a"}
			stream <- finishPart()
		}()
		body := harness.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Equal(t, 6, strings.Count(body, `"type":"text-delta"`))
		assert.Contains(t, body, `"type":"finish"`)
		assert.NotContains(t, body, `"type":"error"`)
	})

	t.Run("idle timeout includes commitment flush", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 25 * time.Millisecond
		harness := newRuntimeHarness(t, limits)
		stream := make(chan provider.StreamPart)
		capturedContext := make(chan context.Context, 1)
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			capturedContext <- ctx
			return &provider.StreamResult{Stream: stream}, nil
		}
		canceledAtWrite := make(chan bool, 2)
		writer := &responseWriterProbe{
			onFlush: func(call int) {
				if call == 1 {
					time.Sleep(50 * time.Millisecond)
				}
			},
			onWrite: func() {
				modelContext := <-capturedContext
				canceledAtWrite <- modelContext.Err() != nil
				capturedContext <- modelContext
			},
		}
		harness.handler.ServeHTTP(writer, streamRequest(`{"prompt":[]}`))
		assert.True(t, <-canceledAtWrite)
		assert.True(t, <-canceledAtWrite)
		assert.Contains(t, writer.body.String(), `"code":"timeout"`)
	})

	t.Run("idle timeout cancels provider before timeout frame", func(t *testing.T) {
		limits := testLimits()
		limits.StreamIdleDuration = 25 * time.Millisecond
		harness := newRuntimeHarness(t, limits)
		stream := make(chan provider.StreamPart)
		capturedContext := make(chan context.Context, 1)
		harness.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
			capturedContext <- ctx
			return &provider.StreamResult{Stream: stream}, nil
		}
		canceledAtWrite := make(chan bool, 2)
		writer := &responseWriterProbe{onWrite: func() {
			modelContext := <-capturedContext
			canceledAtWrite <- modelContext.Err() != nil
			capturedContext <- modelContext
		}}
		harness.handler.ServeHTTP(writer, streamRequest(`{"prompt":[]}`))
		assert.True(t, <-canceledAtWrite)
		assert.True(t, <-canceledAtWrite)
		assert.Equal(t, http.StatusOK, writer.status)
		assert.True(t, strings.HasPrefix(writer.body.String(), string(canonicalEmptyStartFrame)))
		assert.Contains(t, writer.body.String(), `"code":"timeout"`)
	})
}

func TestProviderMetadata_Lifecycle(t *testing.T) {
	for _, mode := range []string{"cancellation", "idle", "deadline", "writer"} {
		t.Run(mode, func(t *testing.T) {
			limits := testLimits()
			if mode == "idle" {
				limits.StreamIdleDuration = 10 * time.Millisecond
			}
			h := newRuntimeHarness(t, limits)
			stopped := make(chan struct{})
			h.model.stream = func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
				stream := make(chan provider.StreamPart, 1)
				stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "text", ProviderMetadata: provider.ProviderMetadata{"future": json.RawMessage(`{"opaque":true}`)}}
				go func() { defer close(stopped); defer close(stream); <-ctx.Done() }()
				return &provider.StreamResult{Stream: stream}, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "deadline" {
				ctx, cancel = context.WithTimeout(ctx, 30*time.Millisecond)
				defer cancel()
			}
			w := &responseWriterProbe{}
			w.onWrite = func() {
				if w.writes == 2 {
					if mode == "cancellation" {
						cancel()
					}
					if mode == "writer" {
						w.writeErr = errors.New("test writer failure")
					}
				}
			}
			h.handler.ServeHTTP(w, streamRequest(`{"prompt":[]}`).WithContext(ctx))
			select {
			case <-stopped:
			case <-time.After(time.Second):
				require.FailNow(t, "provider was not canceled")
			}
			if mode == "writer" {
				assert.Equal(t, 2, w.writes)
				assert.NotContains(t, w.body.String(), "future")
			} else {
				assert.Contains(t, w.body.String(), `"future":{"opaque":true}`)
				assert.Equal(t, 1, strings.Count(w.body.String(), `"type":"error"`))
			}
			assert.NotContains(t, w.body.String(), `"type":"finish"`)
		})
	}
	t.Run("bounded drain after finish", func(t *testing.T) {
		limits := testLimits()
		limits.StreamDrainDuration = 25 * time.Millisecond
		h := newRuntimeHarness(t, limits)
		stop := make(chan struct{})
		done := make(chan struct{})
		h.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			stream := make(chan provider.StreamPart)
			go func() {
				defer close(done)
				defer close(stream)
				finish := finishPart()
				finish.ProviderMetadata = provider.ProviderMetadata{"future": json.RawMessage(`{"final":true}`)}
				select {
				case stream <- finish:
				case <-stop:
					return
				}
				for {
					select {
					case stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "late-private", ProviderMetadata: provider.ProviderMetadata{"future": json.RawMessage(`null`)}}:
					case <-stop:
						return
					}
				}
			}()
			return &provider.StreamResult{Stream: stream}, nil
		}
		t.Cleanup(func() { close(stop); <-done })
		start := time.Now()
		body := h.serve(streamRequest(`{"prompt":[]}`)).Body.String()
		assert.Less(t, time.Since(start), time.Second)
		assert.Contains(t, body, `"future":{"final":true}`)
		assert.Equal(t, 1, strings.Count(body, `"type":"finish"`))
		assert.NotContains(t, body, "late-private")
		assert.Equal(t, 1, strings.Count(body, `"code":"internal_error"`))
		assert.Less(t, strings.Index(body, `"type":"finish"`), strings.Index(body, `"type":"error"`))
	})
}

func TestInvocation_StreamCurrentErrors(t *testing.T) {
	first := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: makeStream(
			provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{Message: "current failure", StatusCode: 503})},
			provider.StreamPart{Type: provider.PartTextStart, ID: "text"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "text", Delta: "after"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "text"}, finishPart())}, nil
	}}
	second := &recordingModel{}
	h := invocationHarness(t, testLimits(), first, second)
	response := h.serve(streamRequest(`{"prompt":[]}`))
	require.Equal(t, http.StatusOK, response.Code)
	body := response.Body.String()
	assert.Contains(t, body, `"nativeError":{"message":"current failure"`)
	assert.Contains(t, body, `"outcome":"selected"`)
	assert.Less(t, strings.Index(body, `"type":"error"`), strings.Index(body, `"type":"text-delta"`))
	finish := body[strings.LastIndex(body, "data: "):]
	assert.NotContains(t, finish, "current failure")
	assert.NotContains(t, body, "selectedAttempt")
	assert.NotContains(t, body, "completion")
	assert.Zero(t, second.callCount())
}

func TestInvocation_StreamDiagnosticsPreservePublicProjection(t *testing.T) {
	for _, tc := range []struct {
		name, envelope, nativeType, nativeCode string
		status, streamStatus                   int
		code                                   errorCode
	}{
		{"compatible inferred 429", `{"message":"busy","type":"rate_limit","code":"429"}`, "rate_limit", `"429"`, 0, 429, "provider_error"},
		{"anthropic selected scalar data", `{"type":"error","error":{"message":"busy","type":"overloaded_error","code":"busy_code","data":"details-canary"}}`, "overloaded_error", `"busy_code"`, 529, 418, "overloaded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serve := func(details *provider.StreamErrorDetails) (errorResponse, []string) {
				api := provider.NewAPICallError(provider.APICallErrorOptions{
					Message: "busy", StatusCode: tc.status, Data: json.RawMessage(tc.envelope), Stream: details,
				})
				first := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					failure := provider.StreamPart{Type: provider.PartError, APICallError: api}
					finish := finishPart()
					if details != nil {
						failure.Disposition = provider.StreamFatalFailure
						finish.Disposition = provider.StreamNativeFailedFinish
					}
					return &provider.StreamResult{Stream: makeStream(failure, finish)}, nil
				}}
				second := &recordingModel{}
				response := invocationHarness(t, testLimits(), first, second).serve(streamRequest(`{"prompt":[]}`))
				require.Equal(t, http.StatusOK, response.Code)
				body := response.Body.String()
				requireStreamBodyMatchesSchema(t, body)
				assert.NotContains(t, body, "details-canary")
				assert.NotContains(t, body, "disposition")
				assert.Zero(t, second.callCount())
				frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
				require.Len(t, frames, 3)
				var result errorResponse
				require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frames[1], "data: ")), &result))
				return result, frames
			}
			before, beforeFrames := serve(nil)
			after, afterFrames := serve(&provider.StreamErrorDetails{
				Origin: provider.StreamErrorProvider, Message: "details-canary", Type: new(tc.nativeType),
				Code: json.RawMessage(tc.nativeCode), StatusCode: tc.streamStatus, IsRetryable: true, Data: json.RawMessage(`"details-canary"`),
			})
			for i := range beforeFrames {
				assert.JSONEq(t, strings.TrimPrefix(beforeFrames[i], "data: "), strings.TrimPrefix(afterFrames[i], "data: "))
			}
			assert.Equal(t, tc.code, after.Error.Code)
			assert.Equal(t, before.Error.StatusCode, after.Error.StatusCode)
			assert.Equal(t, before.Error.Retryable, after.Error.Retryable)
			require.NotNil(t, before.Error.Data)
			require.NotNil(t, after.Error.Data)
			require.NotNil(t, after.Error.Data.NativeError)
			assert.Equal(t, before.Error.Data.NativeError, after.Error.Data.NativeError)
			assert.Equal(t, "busy", after.Error.Data.NativeError.Message)
			assert.Equal(t, tc.nativeType, after.Error.Data.NativeError.Type)
			assert.JSONEq(t, tc.nativeCode, string(after.Error.Data.NativeError.Code))
		})
	}
}

func TestInvocation_CanceledLateDirectSetup(t *testing.T) {
	entered := make(chan struct{})
	first := &recordingModel{stream: func(ctx context.Context, _ provider.CallOptions) (*provider.StreamResult, error) {
		close(entered)
		<-ctx.Done()
		return nil, provider.NewAPICallError(provider.APICallErrorOptions{Message: "unowned late native failure", StatusCode: 401})
	}}
	h := invocationHarness(t, testLimits(), first)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	responses := make(chan string, 1)
	go func() { responses <- h.serve(streamRequest(`{"prompt":[]}`).WithContext(ctx)).Body.String() }()
	<-entered
	cancel()
	var body string
	select {
	case body = <-responses:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not return")
	}
	assert.Contains(t, body, `"outcome":"canceled"`)
	assert.NotContains(t, body, "unowned late native failure")
}

func TestInvocation_CommittedErrorEnrichment(t *testing.T) {
	native := provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 503, Message: strings.Repeat("detail", 16<<10)})
	first := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: makeStream(
			provider.StreamPart{Type: provider.PartError, APICallError: native},
			provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "after"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
			finishPart(),
		)}, nil
	}}
	response := invocationHarness(t, testLimits(), first).serve(streamRequest(`{"prompt":[]}`))
	require.Equal(t, 200, response.Code)
	requireStreamBodyMatchesSchema(t, response.Body.String())
	frames := strings.Split(strings.TrimSuffix(response.Body.String(), "\n\n"), "\n\n")
	require.Len(t, frames, 6)
	assert.Greater(t, len(frames[1]), 64<<10)
	var envelope errorResponse
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frames[1], "data: ")), &envelope))
	assert.Equal(t, 503, envelope.Error.StatusCode)
	assert.Equal(t, errorCode("overloaded"), envelope.Error.Code)
	require.NotNil(t, envelope.Error.Retryable)
	assert.True(t, *envelope.Error.Retryable)
	require.NotNil(t, envelope.Error.Data)
	assert.NotEmpty(t, envelope.Error.Data.Metadata)
	require.NotNil(t, envelope.Error.Data.NativeError)
	assert.Equal(t, native.Message, envelope.Error.Data.NativeError.Message)
	assert.Contains(t, frames[3], `"delta":"after"`)
	assert.Contains(t, frames[5], `"type":"finish"`)
	assert.Equal(t, 1, first.callCount())
}

func TestInvocation_DirectInvalidStreamSetup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result *provider.StreamResult
		status int
	}{
		{"nil result", nil, 500},
		{"nil channel", &provider.StreamResult{}, 500},
		{"EOF before first part", &provider.StreamResult{Stream: makeStream()}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := &recordingModel{stream: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) { return tc.result, nil }}
			response := invocationHarness(t, testLimits(), first).serve(streamRequest(`{"prompt":[]}`))
			require.Equal(t, tc.status, response.Code)
			var metadata provider.ProviderMetadata
			if tc.status == 200 {
				assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
				requireStreamBodyMatchesSchema(t, response.Body.String())
				frames := strings.Split(strings.TrimSuffix(response.Body.String(), "\n\n"), "\n\n")
				require.Len(t, frames, 2)
				var envelope errorResponse
				require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frames[1], "data: ")), &envelope))
				require.NotNil(t, envelope.Error.Data)
				metadata = envelope.Error.Data.Metadata
			} else {
				assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
				var envelope errorResponse
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
				metadata = envelope.Metadata
			}
			var namespace struct {
				Overview *execution.Overview `json:"execution"`
			}
			require.NoError(t, json.Unmarshal(metadata["gateway"], &namespace))
			require.NotNil(t, namespace.Overview)
			require.Len(t, namespace.Overview.Attempts, 1)
			assert.Equal(t, fallback.AttemptFailed, namespace.Overview.Attempts[0].Outcome)
			assert.Equal(t, "A", namespace.Overview.Attempts[0].ModelID)
			assert.Equal(t, 1, first.callCount())
		})
	}
}

func TestStreamCustomContent_Output(t *testing.T) {
	custom := func(kind string, metadata provider.ProviderMetadata) provider.StreamPart {
		return provider.StreamPart{Type: provider.PartCustom, Kind: kind, ProviderMetadata: metadata}
	}
	serve := func(t *testing.T, parts ...provider.StreamPart) string {
		t.Helper()
		harness := newRuntimeHarness(t, testLimits())
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(parts...)}, nil
		}
		response := harness.serve(streamRequest(`{"prompt":[]}`))
		require.Equal(t, http.StatusOK, response.Code)
		return response.Body.String()
	}

	t.Run("custom between open text and tool blocks", func(t *testing.T) {
		body := serve(t,
			provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
			provider.StreamPart{Type: provider.PartToolInputStart, ID: "call", ToolName: "lookup"},
			custom("openai.compaction", provider.ProviderMetadata{"openai": json.RawMessage(`{"itemId":"cmp_1"}`)}),
			provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "x"},
			provider.StreamPart{Type: provider.PartToolInputDelta, ID: "call", Delta: "{}"},
			custom("example.kind", nil),
			provider.StreamPart{Type: provider.PartToolInputEnd, ID: "call"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
			provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call", ToolName: "lookup", Input: "{}"},
			finishPart(),
		)
		requireStreamBodyMatchesSchema(t, body)
		assert.NotContains(t, body, `"code":"internal_error"`)
		var types []string
		for _, frame := range strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n") {
			var event struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(frame, "data: ")), &event))
			types = append(types, event.Type)
		}
		assert.Equal(t, []string{"stream-start", "text-start", "tool-input-start", "custom", "text-delta", "tool-input-delta", "custom", "tool-input-end", "text-end", "tool-call", "finish"}, types)
		assert.Contains(t, body, `data: {"type":"custom","kind":"openai.compaction","providerMetadata":{"openai":{"itemId":"cmp_1"}}}`)
		assert.Contains(t, body, `data: {"type":"custom","kind":"example.kind"}`)
	})

	t.Run("metadata presence", func(t *testing.T) {
		body := serve(t, custom("example.empty", provider.ProviderMetadata{}), custom("example.bare", nil), finishPart())
		requireStreamBodyMatchesSchema(t, body)
		assert.Contains(t, body, `data: {"type":"custom","kind":"example.empty","providerMetadata":{}}`)
		assert.Contains(t, body, `data: {"type":"custom","kind":"example.bare"}`)
	})

	t.Run("response metadata after custom opens a segment", func(t *testing.T) {
		body := serve(t, custom("example.kind", nil), provider.StreamPart{Type: provider.PartResponseMeta, ModelID: "m"}, finishPart())
		requireStreamBodyMatchesSchema(t, body)
		assert.NotContains(t, body, `"type":"error"`)
		assert.Less(t, strings.Index(body, `"type":"custom"`), strings.Index(body, `"type":"response-metadata"`))
		assert.Contains(t, body, `"type":"finish"`)
	})

	t.Run("synthetic message_start shape after response metadata", func(t *testing.T) {
		start := custom("anthropic.message_start", provider.ProviderMetadata{"anthropic": json.RawMessage(`{"id":"msg_1","model":"claude","usage":{"input_tokens":3}}`)})
		body := serve(t,
			provider.StreamPart{Type: provider.PartResponseMeta, ResponseID: "msg_1", ModelID: "claude"},
			start,
			provider.StreamPart{Type: provider.PartTextStart, ID: "a"},
			provider.StreamPart{Type: provider.PartTextDelta, ID: "a", Delta: "hi"},
			provider.StreamPart{Type: provider.PartTextEnd, ID: "a"},
			finishPart(),
		)
		requireStreamBodyMatchesSchema(t, body)
		assert.NotContains(t, body, `"code":"internal_error"`)
		metadata := strings.Index(body, `"type":"response-metadata"`)
		message := strings.Index(body, `"kind":"anthropic.message_start"`)
		text := strings.Index(body, `"type":"text-start"`)
		assert.True(t, metadata >= 0 && metadata < message && message < text, body)
		assert.Contains(t, body, `"providerMetadata":{"anthropic":{"id":"msg_1","model":"claude","usage":{"input_tokens":3}}}`)
	})

	t.Run("large custom event is written whole", func(t *testing.T) {
		harness := newRuntimeHarness(t, testLimits())
		secret := strings.Repeat("x", 2<<20)
		harness.model.stream = func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
			return &provider.StreamResult{Stream: makeStream(
				custom("example.kind", provider.ProviderMetadata{"private": json.RawMessage(`{"secret":"` + secret + `"}`)}),
				finishPart(),
			)}, nil
		}

		response := harness.serve(streamRequest(`{"prompt":[]}`))

		assert.NotContains(t, response.Body.String(), `"code":"internal_error"`)
		assert.Contains(t, response.Body.String(), secret)
		assert.Contains(t, response.Body.String(), `"type":"finish"`)
	})
}
