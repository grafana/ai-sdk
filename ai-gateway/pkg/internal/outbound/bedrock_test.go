package outbound

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bedrockTestClient(t *testing.T, server *httptest.Server, limit int64) *http.Client {
	t.Helper()
	client, err := NewModelClient(time.Second, limit)
	require.NoError(t, err)
	pools := requireBoundedTransport(t, client).bedrock
	for _, pool := range []http.RoundTripper{pools.stream, pools.unary} {
		tr := pool.(*http.Transport)
		tr.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		t.Cleanup(tr.CloseIdleConnections)
	}
	return client
}

func bedrockTestRequest(t *testing.T, baseURL string, stream bool) *http.Request {
	t.Helper()
	endpoint, err := url.Parse(baseURL)
	require.NoError(t, err)
	operation := "/converse"
	if stream {
		operation = "/converse-stream"
	}
	ctx := WithBedrockRequest(t.Context(), endpoint.Host, stream, nil)
	if !stream {
		ctx = WithUnaryRequest(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/model/arn%3Aprofile%2Fname"+operation, strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=DUMMY")
	return req
}

func TestBedrockTransport_SelectsPoolByInvocationMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mantle bool
		stream bool
	}{
		{name: "Converse unary"},
		{name: "Converse stream", stream: true},
		{name: "Mantle unary", mantle: true},
		{name: "Mantle stream", mantle: true, stream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mode string
			roundTrip := func(pool string) http.RoundTripper {
				return responseTransport(func(*http.Request) (*http.Response, error) {
					mode = pool
					return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
				})
			}
			transport := &boundedTransport{
				base:    modelTransports{stream: roundTrip("base stream"), unary: roundTrip("base unary")},
				bedrock: modelTransports{stream: roundTrip("signed stream"), unary: roundTrip("signed unary")},
				limit:   1024,
			}
			const baseURL = "https://provider.example"
			req := bedrockTestRequest(t, baseURL, tc.stream)
			if tc.mantle {
				const endpoint = baseURL + "/responses"
				ctx := WithMantleRequest(req.Context(), endpoint, tc.stream, nil)
				var err error
				req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader("{}"))
				require.NoError(t, err)
			}
			resp, err := transport.RoundTrip(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			expected := "signed unary"
			if tc.stream {
				expected = "signed stream"
			}
			assert.Equal(t, expected, mode)
		})
	}
}

func TestBedrockTransport_StreamExemptionIsOperationAndStatusSpecific(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		stream            bool
		status            int
		readAll           bool
		setupError        bool
	}{
		{"binary success", awsEventStreamMediaType, true, 200, true, false},
		{"binary parameters", awsEventStreamMediaType + "; charset=binary", true, 200, true, false},
		{"unary spoof", awsEventStreamMediaType, false, 200, false, false},
		{"unary SSE spoof", eventStreamMediaType, false, 200, false, false},
		{"stream error spoof", awsEventStreamMediaType, true, 503, false, false},
		{"stream error SSE spoof", eventStreamMediaType, true, 503, false, false},
		{"wrong stream media type", eventStreamMediaType, true, 200, false, true},
		{"invalid stream media parameter", awsEventStreamMediaType + "; invalid", true, 200, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "HTTP/1.1", r.Proto)
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.Equal(t, "{}", string(body))
				w.Header().Set("Content-Type", tc.contentType)
				w.Header().Set("Content-Encoding", "gzip")
				w.WriteHeader(tc.status)
				zip := gzip.NewWriter(w)
				_, _ = io.WriteString(zip, "0123456789")
				_ = zip.Close()
			}))
			defer srv.Close()
			client := bedrockTestClient(t, srv, 5)
			for range 2 {
				resp, err := client.Do(bedrockTestRequest(t, srv.URL, tc.stream))
				if tc.setupError {
					require.ErrorContains(t, err, "unexpected Bedrock stream media type")
					continue
				}
				require.NoError(t, err)
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, resp.Body.Close())
				if tc.readAll {
					require.NoError(t, err)
					assert.Equal(t, "0123456789", string(body))
				} else {
					require.ErrorIs(t, err, ErrResponseTooLarge)
					assert.Equal(t, "01234", string(body))
				}
			}
		})
	}
}

func TestBedrockTransport_ReusesConnectionWithoutReplayingDelivery(t *testing.T) {
	var requests atomic.Int32
	seen := make(chan string, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "HTTP/1.1", r.Proto)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, "{}", string(body))
		seen <- r.RemoteAddr
		switch requests.Add(1) {
		case 1, 3:
			_, _ = io.WriteString(w, "{}")
		case 2:
			conn, _, err := http.NewResponseController(w).Hijack()
			if assert.NoError(t, err) {
				_ = conn.Close()
			}
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	client := bedrockTestClient(t, srv, 32)
	tr := requireBoundedTransport(t, client).bedrock.unary.(*http.Transport)
	assert.False(t, tr.DisableKeepAlives)
	assert.Equal(t, outboundMaxConnsPerHost, tr.MaxConnsPerHost)
	assert.Equal(t, outboundMaxIdleConnsPerHost, tr.MaxIdleConnsPerHost)
	assert.Equal(t, outboundMaxIdleConns, tr.MaxIdleConns)

	first, err := client.Do(bedrockTestRequest(t, srv.URL, false))
	require.NoError(t, err)
	_, err = io.ReadAll(first.Body)
	require.NoError(t, err)
	require.NoError(t, first.Body.Close())

	req := bedrockTestRequest(t, srv.URL, false)
	require.NotNil(t, req.GetBody)
	// Even if a rewindable request and replay hint reach this transport, the
	// nonempty request passed to HTTP/1 does not qualify for replay.
	req.Header.Set("Idempotency-Key", "test-hint")
	resp, err := client.Do(req)
	require.Error(t, err)
	require.Nil(t, resp)
	assert.EqualValues(t, 2, requests.Load(), "warmup and one observed failed delivery")
	assert.Equal(t, <-seen, <-seen, "failed attempt ran on the reused connection")
}
