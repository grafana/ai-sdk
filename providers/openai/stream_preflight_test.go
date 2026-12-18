package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type startupBody struct {
	io.ReadCloser
	closes atomic.Int32
	closed chan struct{}
}

func (b *startupBody) Close() error {
	count := b.closes.Add(1)
	err := b.ReadCloser.Close()
	if count == 1 && b.closed != nil {
		close(b.closed)
	}
	return err
}

func TestDoStream_StartupBudget(t *testing.T) {
	const ignored = `{"type":"unknown_chunk"}`
	const rateLimit = `{"type":"error","code":"rate_limit_exceeded","message":"busy"}`
	const nestedRateLimit = `{"type":"error","sequence_number":1,"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"busy"}}`
	pad := func(data string) string {
		prefix := strings.TrimSuffix(data, "}") + `,"padding":"`
		return prefix + strings.Repeat("a", maxPreflightBytes-len(prefix)-2) + `"}`
	}
	for _, tc := range []struct {
		name      string
		prefix    []string
		failure   string
		handoff   bool
		namedOnly bool
	}{
		{name: "below frame threshold", prefix: slices.Repeat([]string{ignored}, maxPreflightFrames-1), failure: nestedRateLimit},
		{name: "frame threshold", prefix: slices.Repeat([]string{ignored}, maxPreflightFrames), failure: nestedRateLimit, handoff: true},
		{name: "below named-only threshold", prefix: make([]string, maxPreflightFrames-1), failure: rateLimit, namedOnly: true},
		{name: "named-only threshold", prefix: make([]string, maxPreflightFrames), failure: rateLimit, handoff: true, namedOnly: true},
		{name: "byte threshold", prefix: []string{pad(ignored)}, failure: rateLimit, handoff: true},
		{name: "large initial provider error", failure: pad(rateLimit)},
	} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/raw=%t", tc.name, raw), func(t *testing.T) {
				prefix, failure := transportSSE(tc.prefix), transportSSE([]string{tc.failure})
				wantRaw := len(tc.prefix) + 1
				if tc.namedOnly {
					prefix = strings.Repeat("event: ping\n\n", len(tc.prefix))
					wantRaw = 1
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				body := &startupBody{ReadCloser: io.NopCloser(strings.NewReader(prefix + failure))}
				sendFailure := make(chan struct{})
				if tc.handoff {
					reader, writer := io.Pipe()
					body.ReadCloser = reader
					go func() {
						defer func() { _ = writer.Close() }()
						if _, err := io.WriteString(writer, prefix); err != nil {
							return
						}
						select {
						case <-sendFailure:
							_, _ = io.WriteString(writer, failure)
						case <-ctx.Done():
						}
					}()
				}
				m := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					response := transportResponse(r, true)
					response.Body = body
					return response, nil
				})})))
				result, err := m.DoStream(ctx, provider.CallOptions{IncludeRawChunks: raw})
				if !tc.handoff {
					assert.Nil(t, result)
					var apiErr *provider.APICallError
					require.ErrorAs(t, err, &apiErr)
					assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
					assert.True(t, apiErr.IsRetryable)
					assert.Nil(t, apiErr.Stream)
				} else {
					require.NoError(t, err)
					close(sendFailure)
					var rawCount, errorCount int
					for part := range result.Stream {
						switch part.Type {
						case provider.PartRaw:
							rawCount++
						case provider.PartError:
							errorCount++
							require.NotNil(t, part.APICallError)
							assert.Equal(t, http.StatusTooManyRequests, part.APICallError.StatusCode)
							assert.Empty(t, part.Disposition)
							require.NotNil(t, part.APICallError.Stream)
							assert.Equal(t, provider.StreamErrorProvider, part.APICallError.Stream.Origin)
							assert.Equal(t, http.StatusTooManyRequests, part.APICallError.Stream.StatusCode)
							assert.True(t, part.APICallError.Stream.IsRetryable)
							if raw {
								assert.Equal(t, wantRaw, rawCount)
							}
						}
					}
					assert.Equal(t, 1, errorCount)
					if !raw {
						assert.Zero(t, rawCount)
					}
				}
				require.Eventually(t, func() bool { return body.closes.Load() == 1 }, time.Second, time.Millisecond)
			})
		}
	}
}

func TestDoStream_RawInitialError(t *testing.T) {
	m := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		response := transportResponse(r, true)
		response.Body = io.NopCloser(strings.NewReader(transportSSE([]string{`{"type":"error","code":"insufficient_quota","message":"failed"}`})))
		return response, nil
	})})))
	result, err := m.DoStream(t.Context(), provider.CallOptions{IncludeRawChunks: true})
	require.Error(t, err)
	assert.Nil(t, result)
	var apiErr *provider.APICallError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.False(t, apiErr.IsRetryable)
}

func TestOpenAIStreamRawError_QuotaMatching(t *testing.T) {
	for _, tc := range []struct {
		name, raw, code string
		status          int
		override        bool
	}{
		{name: "preserve explicit status", raw: `{"type":"error","error":{"code":503,"type":"insufficient_quota","message":"busy"}}`, code: `503`, status: 503, override: true},
		{name: "string status", raw: `{"type":"error","code":"503","message":"busy"}`, code: `"503"`, status: 503},
		{name: "large numeric code", raw: `{"type":"error","code":9007199254740993,"message":"busy"}`, code: `9007199254740993`, status: 500},
		{name: "code suffix", raw: `{"type":"error","code":"insufficient_quota_pending","message":"busy"}`, code: `"insufficient_quota_pending"`},
		{name: "code casing", raw: `{"type":"error","code":"INSUFFICIENT_QUOTA","message":"busy"}`, code: `"INSUFFICIENT_QUOTA"`},
		{name: "unrecognized nested response.failed type", raw: `{"type":"response.failed","response":{"error":{"code":429,"type":"insufficient_quota","message":"busy"}}}`, code: `429`},
		{name: "message only", raw: `{"type":"error","code":"rate_limit_exceeded","message":"busy: insufficient_quota field unavailable"}`, code: `"rate_limit_exceeded"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := openAIStreamRawError([]byte(tc.raw), "error", responses.ResponseNewParams{}, nil)
			require.NotNil(t, err)
			status := tc.status
			if status == 0 {
				status = http.StatusTooManyRequests
			}
			assert.Equal(t, status, err.StatusCode)
			assert.Equal(t, !tc.override, err.IsRetryable)
			assert.Contains(t, err.Message, "busy")
			assert.Equal(t, tc.raw, err.ResponseBody)
			assert.Equal(t, tc.raw, string(err.Data))
			assert.Nil(t, err.Stream)
			eventType := unmarshalEvent(t, tc.raw).Type
			details, detailErr := normalizedOpenAIStreamError(json.RawMessage(tc.raw), eventType)
			require.NoError(t, detailErr)
			require.NotNil(t, details)
			assert.Equal(t, json.RawMessage(tc.code), details.Code)
			assert.Equal(t, status, details.StatusCode)
			assert.Equal(t, !tc.override, details.IsRetryable)
		})
	}
}

func TestPreflightResponseStream(t *testing.T) {
	requestBody := responses.ResponseNewParams{Model: "gpt-4o"}

	t.Run("pre-cancelled context wins over closed stream", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		items := make(chan responseStreamItem)
		close(items)

		buffered, err := preflightResponseStream(ctx, items, requestBody, nil)
		assert.Nil(t, buffered)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("cancellation while waiting is returned directly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		items := make(chan responseStreamItem)
		result := make(chan error, 1)
		go func() {
			_, err := preflightResponseStream(ctx, items, requestBody, nil)
			result <- err
		}()
		cancel()

		assert.ErrorIs(t, <-result, context.Canceled)
		close(items)
	})

	t.Run("error flushed with in progress is returned", func(t *testing.T) {
		items := make(chan responseStreamItem, 2)
		accepted := unmarshalEvent(t, `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","status":"in_progress"}}`)
		failed := unmarshalEvent(t, `{"type":"error","sequence_number":2,"message":"quota exhausted","code":"insufficient_quota"}`)
		items <- responseStreamItem{event: &accepted}
		items <- responseStreamItem{event: &failed}
		close(items)

		buffered, err := preflightResponseStream(context.Background(), items, requestBody, nil)
		assert.Nil(t, buffered)
		require.Error(t, err)
		var apiErr *provider.APICallError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, 429, apiErr.StatusCode)
		assert.False(t, apiErr.IsRetryable)
		assert.JSONEq(t, `{"type":"error","sequence_number":2,"message":"quota exhausted","code":"insufficient_quota"}`, apiErr.ResponseBody)
		assert.NotEmpty(t, apiErr.RequestBodyValues)
	})

	t.Run("named-only frames do not restart accepted grace", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			items := make(chan responseStreamItem, 2)
			accepted := unmarshalEvent(t, `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","status":"in_progress"}}`)
			failed := unmarshalEvent(t, `{"type":"error","sequence_number":2,"message":"late failure","code":"rate_limit_error"}`)
			items <- responseStreamItem{event: &accepted}
			go func() {
				time.Sleep(acceptedStreamErrorGrace / 2)
				items <- responseStreamItem{}
				time.Sleep(acceptedStreamErrorGrace * 3 / 4)
				items <- responseStreamItem{event: &failed}
				close(items)
			}()

			start := time.Now()
			buffered, err := preflightResponseStream(t.Context(), items, requestBody, nil)
			require.NoError(t, err)
			require.Len(t, buffered, 1)
			assert.Equal(t, acceptedStreamErrorGrace, time.Since(start))

			parts := make(chan provider.StreamPart, 8)
			go func() {
				defer close(parts)
				consumeStream(t.Context(), items, buffered, parts, nil, buildResult{}, requestBody, nil, seqIDGen(), "openai", nil)
			}()
			var got []provider.StreamPart
			for part := range parts {
				got = append(got, part)
			}
			require.Len(t, got, 3)
			assert.Equal(t, provider.PartStreamStart, got[0].Type)
			assert.Equal(t, provider.PartError, got[1].Type)
			require.NotNil(t, got[1].APICallError)
			assert.Equal(t, 429, got[1].APICallError.StatusCode)
			assert.Equal(t, provider.PartFinish, got[2].Type)
			require.NotNil(t, got[2].FinishReason)
			assert.Equal(t, provider.FinishReasonError, got[2].FinishReason.Unified)
		})
	})

	t.Run("parsed events restart accepted grace", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			items := make(chan responseStreamItem, 2)
			accepted := unmarshalEvent(t, `{"type":"response.in_progress"}`)
			ignored := unmarshalEvent(t, `{"type":"unknown_chunk"}`)
			failed := unmarshalEvent(t, `{"type":"error","message":"busy","code":"rate_limit_error"}`)
			items <- responseStreamItem{event: &accepted}
			go func() {
				time.Sleep(acceptedStreamErrorGrace / 2)
				items <- responseStreamItem{event: &ignored}
				time.Sleep(acceptedStreamErrorGrace * 3 / 4)
				items <- responseStreamItem{event: &failed}
				close(items)
			}()
			_, err := preflightResponseStream(t.Context(), items, requestBody, nil)
			var apiErr *provider.APICallError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
		})
	})

	t.Run("response failed returns structured error", func(t *testing.T) {
		items := make(chan responseStreamItem, 1)
		failed := unmarshalEvent(t, `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_1","status":"failed","error":{"message":"bad input","code":"invalid_request_error"}}}`)
		items <- responseStreamItem{event: &failed}
		close(items)

		_, err := preflightResponseStream(context.Background(), items, requestBody, nil)
		require.Error(t, err)
		var apiErr *provider.APICallError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, 400, apiErr.StatusCode)
		assert.Equal(t, "bad input", apiErr.Message)
	})

	t.Run("first output returns immediately with buffered events", func(t *testing.T) {
		items := make(chan responseStreamItem, 2)
		created := unmarshalEvent(t, `{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress"}}`)
		output := unmarshalEvent(t, `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`)
		items <- responseStreamItem{event: &created}
		items <- responseStreamItem{event: &output}
		close(items)

		buffered, err := preflightResponseStream(context.Background(), items, requestBody, nil)
		require.NoError(t, err)
		require.Len(t, buffered, 2)
	})
}
