package bedrock

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newStubBedrockProvider(t *testing.T, handler http.Handler) provider.LanguageModel {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return New("anthropic.claude-sonnet-4-5-20250929-v1:0",
		WithRegion("us-east-1"),
		WithBaseURL(server.URL),
		WithCredentials(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")),
	)
}

func TestEncodeModelIDPathSegment(t *testing.T) {
	tests := []struct {
		name    string
		modelID string
		want    string
	}{
		{
			name:    "standard model id",
			modelID: "anthropic.claude-sonnet-4-5-20250929-v1:0",
			want:    "anthropic.claude-sonnet-4-5-20250929-v1%3A0",
		},
		{
			name:    "application inference profile ARN",
			modelID: "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc123xyz",
			want:    "arn%3Aaws%3Abedrock%3Aus-east-1%3A123456789012%3Aapplication-inference-profile%2Fabc123xyz",
		},
		{
			name:    "inference profile ARN",
			modelID: "arn:aws:bedrock:eu-west-1:474668406012:inference-profile/eu.amazon.nova-lite-v1:0",
			want:    "arn%3Aaws%3Abedrock%3Aeu-west-1%3A474668406012%3Ainference-profile%2Feu.amazon.nova-lite-v1%3A0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, encodeModelIDPathSegment(tt.modelID))
		})
	}
}

func TestInferenceProfileARNRequestPath(t *testing.T) {
	const modelID = "arn:aws:bedrock:eu-west-1:474668406012:inference-profile/eu.amazon.nova-lite-v1:0"
	const encodedModelID = "arn%3Aaws%3Abedrock%3Aeu-west-1%3A474668406012%3Ainference-profile%2Feu.amazon.nova-lite-v1%3A0"

	t.Run("generate", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/model/"+encodedModelID+"/converse", r.URL.EscapedPath())
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1}}`))
		}))
		defer server.Close()
		model := New(modelID, WithRegion("us-east-1"), WithBaseURL(server.URL), WithCredentials(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")))
		_, err := model.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
	})

	t.Run("stream", func(t *testing.T) {
		frames := encodeFixtures(t,
			`{"messageStart":{"role":"assistant"}}`,
			`{"messageStop":{"stopReason":"end_turn"}}`,
			`{"metadata":{"usage":{"inputTokens":1,"outputTokens":1}}}`,
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/model/"+encodedModelID+"/converse-stream", r.URL.EscapedPath())
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			_, _ = w.Write(frames)
		}))
		defer server.Close()
		model := New(modelID, WithRegion("us-east-1"), WithBaseURL(server.URL), WithCredentials(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")))
		result, err := model.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
		require.NoError(t, err)
		for range result.Stream {
		}
	})
}

func TestDoGenerate_Success(t *testing.T) {
	respBody := `{
		"output": {"message": {"role": "assistant", "content": [{"text": "hello"}]}},
		"stopReason": "end_turn",
		"usage": {"inputTokens": 10, "outputTokens": 5}
	}`
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, strings.HasSuffix(r.URL.Path, "/converse"))
		body, _ := io.ReadAll(r.Body)
		var req converseInput
		require.NoError(t, json.Unmarshal(body, &req))
		require.NotEmpty(t, req.Messages)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Amzn-RequestId", "req-abc")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(respBody))
		require.NoError(t, err)
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := lm.DoGenerate(ctx, provider.CallOptions{
		Prompt: []provider.Message{provider.UserText("hi")},
	})
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	assert.Equal(t, "hello", result.Content[0].Text)
	assert.Equal(t, "req-abc", result.Response.ID)
}

func TestDoGenerate_NonRetryableError(t *testing.T) {
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"message":"validation failed","type":"ValidationException"}`))
		require.NoError(t, err)
	}))

	ctx := context.Background()
	_, err := lm.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.Error(t, err)
	apiErr, ok := err.(*provider.APICallError)
	require.True(t, ok, "expected *APICallError, got %T", err)
	assert.Equal(t, 400, apiErr.StatusCode)
	assert.False(t, apiErr.IsRetryable)
	assert.Contains(t, apiErr.Message, "validation failed")
}

func TestDoGenerate_RetryableError(t *testing.T) {
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, err := w.Write([]byte(`{"message":"rate","type":"ThrottlingException"}`))
		require.NoError(t, err)
	}))

	_, err := lm.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.Error(t, err)
	apiErr := err.(*provider.APICallError)
	assert.Equal(t, 429, apiErr.StatusCode)
	assert.True(t, apiErr.IsRetryable)
}

func TestDoGenerate_5xxRetryable(t *testing.T) {
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, err := w.Write([]byte(`{"message":"unavailable"}`))
		require.NoError(t, err)
	}))
	_, err := lm.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.Error(t, err)
	apiErr := err.(*provider.APICallError)
	assert.Equal(t, 503, apiErr.StatusCode)
	assert.True(t, apiErr.IsRetryable)
}

func TestDoStream_Success(t *testing.T) {
	frames := encodeFixtures(t,
		`{"messageStart":{"role":"assistant"}}`,
		`{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}`,
		`{"contentBlockStop":{"contentBlockIndex":0}}`,
		`{"messageStop":{"stopReason":"end_turn"}}`,
		`{"metadata":{"usage":{"inputTokens":1,"outputTokens":1}}}`,
	)
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, strings.HasSuffix(r.URL.Path, "/converse-stream"))
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write(frames)
		require.NoError(t, err)
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := lm.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.NoError(t, err)

	var parts []provider.StreamPart
	for p := range result.Stream {
		parts = append(parts, p)
	}
	require.NotEmpty(t, parts)
	assert.Equal(t, provider.PartStreamStart, parts[0].Type)
	last := parts[len(parts)-1]
	assert.Equal(t, provider.PartFinish, last.Type)
	require.NotNil(t, last.FinishReason)
	assert.Equal(t, provider.FinishReasonStop, last.FinishReason.Unified)
}

func TestDoStream_CompleteHTTPErrorDiscriminatorDeterminesRetryability(t *testing.T) {
	for _, tc := range []struct{ header, body string }{
		{"ServiceUnavailableException:trace", `{"message":"retryable from header"}`},
		{"", `{"__type":"aws.bedrock#ThrottlingException","message":"retryable from body"}`},
	} {
		lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Amzn-Errortype", tc.header)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, tc.body)
		}))
		_, err := lm.DoStream(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
		var api *provider.APICallError
		require.ErrorAs(t, err, &api)
		assert.Equal(t, http.StatusBadRequest, api.StatusCode)
		assert.True(t, api.IsRetryable)
		assert.Contains(t, api.Message, "retryable")
	}
}

func TestDoStream_HTTPErrorBeforeStream(t *testing.T) {
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"message":"bad","type":"ValidationException"}`))
		require.NoError(t, err)
	}))

	_, err := lm.DoStream(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.Error(t, err)
	apiErr := err.(*provider.APICallError)
	assert.Equal(t, 400, apiErr.StatusCode)
	assert.False(t, apiErr.IsRetryable)
}

func TestDoStream_TransportFailureMidStream(t *testing.T) {
	text := encodeFixture(t, `{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"hi"}}}`)
	stop := encodeFixture(t, `{"messageStop":{"stopReason":"end_turn"}}`)
	body := append(text, stop[:len(stop)/2]...)
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, err := w.Write(body)
		assert.NoError(t, err)
	}))

	result, err := lm.DoStream(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.NoError(t, err)

	var parts []provider.StreamPart
	for part := range result.Stream {
		parts = append(parts, part)
	}
	deltas := findParts(parts, provider.PartTextDelta)
	require.Len(t, deltas, 1)
	assert.Equal(t, "hi", parts[deltas[0]].Delta)
	require.Equal(t, []int{len(parts) - 1}, findParts(parts, provider.PartError))
	apiErr := parts[len(parts)-1].APICallError
	require.NotNil(t, apiErr)
	assert.True(t, apiErr.IsRetryable)
	assert.ErrorIs(t, apiErr, io.ErrUnexpectedEOF)
	assert.Empty(t, findParts(parts, provider.PartFinish))
}

func TestDoStream_ContextCancellation(t *testing.T) {
	// Slow handler so cancellation kicks in.
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.WriteHeader(http.StatusOK)
		// Sleep then write -- we expect the client to abort before this.
		time.Sleep(500 * time.Millisecond)
	}))

	ctx, cancel := context.WithCancel(context.Background())
	result, err := lm.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("x")}})
	require.NoError(t, err)
	cancel()
	// Drain channel — no panic, no infinite block.
	for range result.Stream {
	}
}

func TestDoStream_EOFBeforeMessageStop(t *testing.T) {
	const toolStart = `{"contentBlockStart":{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"call-1","name":"weather"}}}}`
	const blockStop = `{"contentBlockStop":{"contentBlockIndex":0}}`
	const textDelta = `{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"partial"}}}`
	for _, tc := range []struct {
		name      string
		lines     []string
		partType  provider.StreamPartType
		wantDelta string
		wantEnd   provider.StreamPartType
		wantTool  bool
		withError bool
		metadata  bool
	}{
		{name: "empty body"},
		{
			name: "partial text",
			lines: []string{
				`{"messageStart":{"role":"assistant"}}`,
				textDelta,
			},
			partType: provider.PartTextDelta, wantDelta: "partial",
		},
		{
			name: "closed text block", lines: []string{textDelta, blockStop},
			partType: provider.PartTextDelta, wantDelta: "partial", wantEnd: provider.PartTextEnd,
		},
		{
			name:     "partial reasoning",
			lines:    []string{`{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"Considering"}}}}`},
			partType: provider.PartReasoningDelta, wantDelta: "Considering",
		},
		{
			name:     "partial tool input",
			lines:    []string{toolStart, `{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"city\":"}}}}`},
			partType: provider.PartToolInputDelta, wantDelta: `{"city":`,
		},
		{
			name:     "completed tool call",
			lines:    []string{toolStart, `{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"city\":\"Paris\"}"}}}}`, blockStop},
			partType: provider.PartToolInputDelta, wantDelta: `{"city":"Paris"}`, wantEnd: provider.PartToolInputEnd, wantTool: true,
		},
		{
			name: "error then EOF", lines: []string{textDelta},
			partType: provider.PartTextDelta, wantDelta: "partial", withError: true,
		},
		{
			name:     "metadata without messageStop",
			lines:    []string{`{"metadata":{"usage":{"inputTokens":10,"outputTokens":5},"serviceTier":{"type":"priority"}}}`},
			metadata: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := encodeFixtures(t, tc.lines...)
			if tc.withError {
				body = append(body, encodeFrame(frameHeader{MessageType: "exception", ExceptionType: "modelStreamErrorException"}, []byte(`{"message":"Stream failed"}`))...)
			}
			lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.True(t, strings.HasSuffix(r.URL.Path, "/converse-stream"))
				w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
				_, _ = w.Write(body)
			}))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := lm.DoStream(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}})
			require.NoError(t, err)
			var parts []provider.StreamPart
			for part := range result.Stream {
				parts = append(parts, part)
			}
			require.NoError(t, ctx.Err())
			if tc.partType != "" {
				indices := findParts(parts, tc.partType)
				require.Len(t, indices, 1)
				assert.Equal(t, tc.wantDelta, parts[indices[0]].Delta)
			}
			for _, partType := range []provider.StreamPartType{provider.PartTextEnd, provider.PartReasoningEnd, provider.PartToolInputEnd} {
				ends := findParts(parts, partType)
				if tc.wantEnd == partType {
					assert.Len(t, ends, 1, partType)
				} else {
					assert.Empty(t, ends, partType)
				}
			}
			calls := findParts(parts, provider.PartToolCall)
			if tc.wantTool {
				require.Len(t, calls, 1)
				assert.Equal(t, "call-1", parts[calls[0]].ToolCallID)
				assert.JSONEq(t, `{"city":"Paris"}`, parts[calls[0]].Input)
			} else {
				assert.Empty(t, calls)
			}
			errors := findParts(parts, provider.PartError)
			want := provider.FinishReasonInterrupted
			if tc.withError {
				require.Equal(t, []int{len(parts) - 2}, errors)
				require.NotNil(t, parts[errors[0]].APICallError)
				assert.Contains(t, parts[errors[0]].APICallError.Message, "Stream failed")
				want = provider.FinishReasonError
			} else {
				assert.Empty(t, errors)
			}
			finishes := findParts(parts, provider.PartFinish)
			require.Equal(t, []int{len(parts) - 1}, finishes)
			finish := parts[finishes[0]]
			require.NotNil(t, finish.FinishReason)
			assert.Equal(t, provider.FinishReason{Unified: want}, *finish.FinishReason)
			require.NotNil(t, finish.Usage)
			if tc.metadata {
				assert.Equal(t, new(10), finish.Usage.InputTokens.Total)
				assert.Equal(t, new(5), finish.Usage.OutputTokens.Total)
				assert.JSONEq(t, `{"serviceTier":{"type":"priority"}}`, string(finish.ProviderMetadata["amazonBedrock"]))
				assert.Equal(t, finish.ProviderMetadata["amazonBedrock"], finish.ProviderMetadata["bedrock"])
			} else {
				assert.Equal(t, &provider.Usage{}, finish.Usage)
			}
		})
	}
}

func TestDoGenerate_RequestSignedAndBodyRoundtrip(t *testing.T) {
	var seenAuth string
	var seenBody string
	lm := newStubBedrockProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		seenBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1}}`))
		require.NoError(t, err)
	}))

	_, err := lm.DoGenerate(context.Background(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("ping")}})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(seenAuth, "AWS4-HMAC-SHA256"), "expected SigV4, got %q", seenAuth)
	assert.Contains(t, seenBody, `"messages":[{"role":"user"`)
}
