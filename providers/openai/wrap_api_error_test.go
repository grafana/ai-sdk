package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoGenerate_APIError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request","type":"invalid_request_error","code":"invalid"}}`))
	}))
	defer srv.Close()

	m := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
	)

	_, err := m.DoGenerate(context.Background(), provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hi")},
	})
	require.Error(t, err)

	var apiErr *provider.APICallError
	require.True(t, errors.As(err, &apiErr), "error should be *provider.APICallError, got %T", err)
	assert.Equal(t, 400, apiErr.StatusCode)
	assert.Contains(t, apiErr.Message, "bad request")
	assert.False(t, apiErr.IsRetryable)
	assert.NotEmpty(t, apiErr.Data, "structured error data should be present")
}

func TestDoStream_APIError_ReturnsErrorBeforeStream(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited","type":"rate_limit_error"}}`))
	}))
	defer srv.Close()

	m := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
	)

	res, err := m.DoStream(context.Background(), provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hi")},
	})
	require.Error(t, err)
	assert.Nil(t, res)
	var apiErr *provider.APICallError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, 429, apiErr.StatusCode)
	assert.True(t, apiErr.IsRetryable)
}

func TestDoStream_NestedSSEErrorReturnsStructuredError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Test-Response", "present")
		_, _ = w.Write([]byte("data: {\"type\":\"error\",\"error\":{\"message\":\"quota exhausted\",\"type\":\"insufficient_quota\"}}\n\n"))
	}))
	defer srv.Close()

	m := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
	)
	result, err := m.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.Error(t, err)
	assert.Nil(t, result)
	var apiErr *provider.APICallError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, 429, apiErr.StatusCode)
	assert.False(t, apiErr.IsRetryable)
	assert.Contains(t, apiErr.URL, srv.URL)
	assert.Equal(t, []string{"present"}, apiErr.ResponseHeaders["X-Test-Response"])
	assert.JSONEq(t, `{"type":"error","error":{"message":"quota exhausted","type":"insufficient_quota"}}`, string(apiErr.Data))
}

func TestDoStream_LateSSEErrorEmitsErrorAndFinish(t *testing.T) {
	for _, tc := range []struct {
		name, frame, tail, metadata, kind string
		finishReason                      provider.UnifiedFinishReason
		disposition                       provider.StreamDisposition
	}{
		{
			name:     "nested error",
			frame:    `{"type":"error","sequence_number":2,"error":{"message":"late quota error","type":"insufficient_quota","code":"insufficient_quota"}}`,
			tail:     `{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","status":"failed","error":{"message":"late quota error","code":"insufficient_quota"},"incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`,
			metadata: `{"responseId":"resp_1"}`,
			kind:     "insufficient_quota", finishReason: provider.FinishReasonLength, disposition: provider.StreamNativeFailedFinish,
		},
		{
			name:     "response.failed",
			frame:    `{"type":"response.failed","sequence_number":2,"response":{"id":"resp_1","status":"failed","error":{"message":"late quota error","code":"insufficient_quota"}}}`,
			metadata: `{"responseId":"resp_1"}`,
			kind:     "response.failed", finishReason: provider.FinishReasonError, disposition: provider.StreamNativeFailedFinish,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				flusher := w.(http.Flusher)
				_, _ = w.Write([]byte("data: " + `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","created_at":1,"model":"gpt-4o","status":"in_progress"}}` + "\n\n"))
				flusher.Flush()
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_, _ = w.Write([]byte("data: " + tc.frame + "\n\n"))
				if tc.tail != "" {
					_, _ = w.Write([]byte("data: " + tc.tail + "\n\n"))
				}
			}))
			defer srv.Close()

			m := NewResponses("test-key", "gpt-4o",
				WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
			)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			result, err := m.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
			require.NoError(t, err)
			require.NotNil(t, result)
			start, ok := <-result.Stream
			require.True(t, ok)
			require.Equal(t, provider.PartStreamStart, start.Type)
			close(release)

			var parts []provider.StreamPart
			for part := range result.Stream {
				parts = append(parts, part)
			}
			require.Equal(t, []provider.StreamPartType{provider.PartError, provider.PartFinish}, partTypes(parts))
			apiErr := parts[0].APICallError
			require.NotNil(t, apiErr)
			assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
			assert.False(t, apiErr.IsRetryable)
			assert.Equal(t, "late quota error", apiErr.Message)
			assert.JSONEq(t, tc.frame, apiErr.ResponseBody)
			assert.JSONEq(t, tc.frame, string(apiErr.Data))
			require.NotNil(t, apiErr.Stream)
			assert.Equal(t, provider.StreamErrorProvider, apiErr.Stream.Origin)
			assert.Equal(t, new(tc.kind), apiErr.Stream.Type)
			assert.Equal(t, json.RawMessage(`"insufficient_quota"`), apiErr.Stream.Code)
			assert.Equal(t, http.StatusTooManyRequests, apiErr.Stream.StatusCode)
			assert.False(t, apiErr.Stream.IsRetryable)
			require.NotNil(t, parts[1].FinishReason)
			assert.Empty(t, parts[0].Disposition)
			assert.Equal(t, tc.disposition, parts[1].Disposition)
			assert.Equal(t, tc.finishReason, parts[1].FinishReason.Unified)
			if tc.tail != "" {
				require.NotNil(t, parts[1].Usage)
				assert.Equal(t, new(4), parts[1].Usage.InputTokens.Total)
			}
			assert.JSONEq(t, tc.metadata, string(parts[1].ProviderMetadata["openai"]))
		})
	}
}

func TestDoStream_CancelWithoutConsumingReleasesResponse(t *testing.T) {
	requestDone := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(requestDone)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"resp_1\",\"created_at\":1,\"model\":\"gpt-4o\",\"object\":\"response\",\"status\":\"in_progress\",\"output\":[]}}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_item.added\",\"sequence_number\":1,\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"status\":\"in_progress\",\"content\":[]}}\n\n"))
		flusher.Flush()
		for i := 0; i < 300; i++ {
			_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"x\"}\n\n"))
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	m := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
	)
	result, err := m.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.NoError(t, err)
	require.NotNil(t, result)
	cancel()

	select {
	case <-requestDone:
	case <-time.After(2 * time.Second):
		t.Fatal("stream response was not released after cancellation")
	}
}

func TestDoStream_TransportErrorIsRetryableAndAllowsFallback(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed")
	})}
	primary := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL("https://api.test/v1"), option.WithHTTPClient(client), option.WithMaxRetries(0)),
	)

	result, err := primary.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.Error(t, err)
	assert.Nil(t, result)
	var apiErr *provider.APICallError
	require.True(t, errors.As(err, &apiErr))
	assert.True(t, apiErr.IsRetryable)
	assert.Contains(t, apiErr.URL, "https://api.test/v1/responses")

	model, err := fallback.New(primary, &fallbackSuccessModel{})
	require.NoError(t, err)
	result, err = model.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.NoError(t, err)
	var text string
	for part := range result.Stream {
		if part.Type == provider.PartTextDelta {
			text += part.Delta
		}
	}
	assert.Equal(t, "fallback", text)
}

type fallbackSuccessModel struct{}

func (*fallbackSuccessModel) SpecificationVersion() string               { return "v4" }
func (*fallbackSuccessModel) Provider() string                           { return "fallback" }
func (*fallbackSuccessModel) ModelID() string                            { return "fallback-model" }
func (*fallbackSuccessModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (*fallbackSuccessModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, nil
}
func (*fallbackSuccessModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	stream := make(chan provider.StreamPart, 2)
	stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "text-1", Delta: "fallback"}
	stream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &provider.FinishReason{Unified: provider.FinishReasonStop}}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func TestDoStream_NestedSSEErrorAllowsFallback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"error\",\"error\":{\"message\":\"rate limit reached\",\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\"}}\n\n"))
	}))
	defer srv.Close()

	primary := NewResponses("test-key", "gpt-4o",
		WithRequestOptions(option.WithBaseURL(srv.URL), option.WithHTTPClient(srv.Client()), option.WithMaxRetries(0)),
	)
	model, err := fallback.New(primary, &fallbackSuccessModel{})
	require.NoError(t, err)

	result, err := model.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
	require.NoError(t, err)
	var text string
	for part := range result.Stream {
		if part.Type == provider.PartTextDelta {
			text += part.Delta
		}
	}
	assert.Equal(t, "fallback", text)
}

func TestNewResponses_DoesNotPanic(t *testing.T) {
	require.NotPanics(t, func() {
		_ = NewResponses("k", "gpt-4o")
	})
}
