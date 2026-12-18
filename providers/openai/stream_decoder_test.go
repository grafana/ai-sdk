package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/provider"
	openaisdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoStream_CancelWithoutConsumer(t *testing.T) {
	reader, writer := io.Pipe()
	writerDone := make(chan struct{})
	readAhead := make(chan struct{})
	payload := strings.TrimSuffix(transportEvents[1], "}") + `,"padding":"` + strings.Repeat("a", 8<<10) + `"}`
	frame := transportSSE([]string{payload})
	go func() {
		defer close(writerDone)
		defer func() { _ = writer.Close() }()
		for range 8 {
			if _, err := io.WriteString(writer, frame); err != nil {
				return
			}
		}
		close(readAhead)
	}()
	m := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithMaxRetries(0), option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		response := transportResponse(r, true)
		response.Body = reader
		return response, nil
	})})))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := m.DoStream(ctx, provider.CallOptions{IncludeRawChunks: true})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(result.Stream) == cap(result.Stream) }, time.Second, time.Millisecond)
	select {
	case <-readAhead:
		t.Error("decoded eight frames without a consumer")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case <-writerDone:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "cancel did not close the response body")
	}
}

func TestConsumeStreamParts_CanceledAtEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	items := make(chan responseStreamItem)
	endStream := sync.OnceFunc(func() {
		cancel()
		close(items)
	})
	defer endStream()
	ch := make(chan provider.StreamPart, 8)
	start := unmarshalEvent(t, transportEvents[0])
	delta := unmarshalEvent(t, transportEvents[1])
	go func() {
		defer close(ch)
		consumeStreamParts(ctx, items, []responseStreamItem{{event: &start}, {event: &delta}}, ch, nil, buildResult{}, responses.ResponseNewParams{}, nil, seqIDGen(), "openai")
	}()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for _, want := range []provider.StreamPartType{provider.PartStreamStart, provider.PartResponseMeta, provider.PartTextDelta} {
		select {
		case part, ok := <-ch:
			require.True(t, ok, "stream closed before %s", want)
			require.Equal(t, want, part.Type)
		case <-timer.C:
			require.FailNow(t, "stream did not emit "+string(want))
		}
	}
	endStream()
	select {
	case _, ok := <-ch:
		assert.False(t, ok, "cancellation cannot produce a finish")
	case <-timer.C:
		require.FailNow(t, "stream did not close after cancellation")
	}
}

func TestConsumeStream_CancelStalledConsumer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := append([]string(nil), transportEvents[:1]...)
	for range 512 {
		events = append(events, transportEvents[1])
	}
	body := &startupBody{ReadCloser: io.NopCloser(strings.NewReader(transportSSE(events)))}
	response := &http.Response{Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
	items := pumpResponseStream(ctx, response, nil, true, maxResponsesEventSize)
	output := make(chan provider.StreamPart, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		consumeStream(ctx, items, nil, output, nil, buildResult{}, responses.ResponseNewParams{}, response, func() string { return "id" }, "openai", nil)
	}()
	require.Eventually(t, func() bool { return len(output) == cap(output) }, time.Second, time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		require.FailNow(t, "producer required output reads after cancellation")
	}
	require.Eventually(t, func() bool { return body.closes.Load() == 1 }, time.Second, time.Millisecond)
}

func TestDoStream_ResponseBodyOwnership(t *testing.T) {
	for _, cancelStream := range []bool{false, true} {
		name := "completed"
		if cancelStream {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			contentType := "application/x-aisdk-decoder-" + name
			var decoderCalls atomic.Int32
			ssestream.RegisterDecoder(contentType, func(body io.ReadCloser) ssestream.Decoder {
				decoderCalls.Add(1)
				return ssestream.NewDecoder(&http.Response{Body: body})
			})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/responses", r.URL.Path)
				assert.Equal(t, "Bearer sdk-key", r.Header.Get("Authorization"))
				assert.Equal(t, "client", r.Header.Get("X-SDK-Client"))
				assert.Equal(t, "call", r.Header.Get("X-SDK-Call"))
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Equal(t, true, body["stream"])
				w.Header().Set("Content-Type", contentType)
				_, err := io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"delta\":\"hello\"}\n\n")
				assert.NoError(t, err)
				if cancelStream {
					assert.NoError(t, http.NewResponseController(w).Flush())
					<-r.Context().Done()
					return
				}
				_, err = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\ndata: [DONE]\n\n")
				assert.NoError(t, err)
			}))
			defer server.Close()
			httpClient := server.Client()
			transport := httpClient.Transport
			var responseBody *startupBody
			httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				response, err := transport.RoundTrip(r)
				if err != nil {
					return nil, err
				}
				responseBody = &startupBody{ReadCloser: response.Body, closed: make(chan struct{})}
				response.Body = responseBody
				return response, nil
			})
			client := openaisdk.NewClient(option.WithHTTPClient(httpClient), option.WithAPIKey("sdk-key"), option.WithBaseURL(server.URL), option.WithHeader("X-SDK-Client", "client"), option.WithMaxRetries(0))
			model := NewResponsesWithClient(client, "gpt-4o")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result, err := model.DoStream(ctx, provider.CallOptions{Headers: map[string]string{"X-SDK-Call": "call"}, IncludeRawChunks: true})
			require.NoError(t, err)
			var text string
			for part := range result.Stream {
				if part.Type == provider.PartTextDelta {
					text += part.Delta
					if cancelStream {
						cancel()
					}
				}
			}
			assert.Equal(t, "hello", text)
			assert.Zero(t, decoderCalls.Load())
			require.NotNil(t, responseBody)
			select {
			case <-responseBody.closed:
			case <-time.After(5 * time.Second):
				require.FailNow(t, "response body was not closed")
			}
			assert.Equal(t, int32(1), responseBody.closes.Load())
		})
	}
}
