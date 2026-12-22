package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	outboundDialTimeout           = 5 * time.Second
	outboundTLSHandshakeTimeout   = 5 * time.Second
	outboundExpectContinueTimeout = time.Second
	outboundIdleConnTimeout       = 90 * time.Second
	outboundMaxIdleConns          = 32
	outboundMaxIdleConnsPerHost   = 8
	outboundMaxConnsPerHost       = 32

	eventStreamMediaType    = "text/event-stream"
	awsEventStreamMediaType = "application/vnd.amazon.eventstream"
)

var (
	// ErrResponseTooLarge reports that an outbound decompressed body exceeded its limit.
	ErrResponseTooLarge = errors.New("gateway outbound: response exceeds byte limit")
)

// NewModelClient returns the shared model client. It rejects redirects, limits
// decoded non-stream bodies, and caps the header wait unless marked unary.
func NewModelClient(headerTimeout time.Duration, responseBytes int64, options ...Option) (*http.Client, error) {
	if headerTimeout <= 0 {
		return nil, fmt.Errorf("gateway outbound: timeout must be positive")
	}
	if responseBytes <= 0 {
		return nil, fmt.Errorf("gateway outbound: response byte limit must be positive")
	}
	transport := &boundedTransport{
		base:    modelTransports{stream: newTransport(headerTimeout), unary: newTransport(0)},
		bedrock: modelTransports{stream: newHTTP1Transport(headerTimeout), unary: newHTTP1Transport(0)},
		limit:   responseBytes,
	}
	for _, option := range options {
		option(transport)
	}
	return &http.Client{Transport: transport, CheckRedirect: rejectRedirect}, nil
}

// Option configures the model client.
type Option func(*boundedTransport)

// WithConnectionWaitObserver reports, for each request, how long it took to
// obtain a connection. That includes waiting behind the per-host connection
// limit, plus any dial and TLS handshake when no idle connection is reused.
func WithConnectionWaitObserver(observe func(time.Duration)) Option {
	return func(transport *boundedTransport) { transport.observeWait = observe }
}

// NewProbeTransport uses the streaming transport's proxy and timeout policy,
// but disables connection reuse and HTTP/2 so a failed request is not replayed.
// The caller owns the probe's deadline and decoded response byte limit.
func NewProbeTransport(headerTimeout time.Duration) *http.Transport {
	transport := newHTTP1Transport(headerTimeout)
	transport.DisableKeepAlives = true
	return transport
}

func newHTTP1Transport(headerTimeout time.Duration) *http.Transport {
	transport := newTransport(headerTimeout)
	transport.ForceAttemptHTTP2 = false
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	return transport
}

// ValidateEndpoint validates a credential-free hierarchical http or https
// endpoint URL.
func ValidateEndpoint(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("gateway outbound: endpoint is not a valid URL")
	}
	if !parsed.IsAbs() || parsed.Opaque != "" || parsed.Host == "" {
		return nil, fmt.Errorf("gateway outbound: endpoint must be an absolute hierarchical URL with a host")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, fmt.Errorf("gateway outbound: endpoint must not contain userinfo, query, forced query, or fragment")
	}
	if scheme := strings.ToLower(parsed.Scheme); scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("gateway outbound: endpoint must use http or https")
	}
	return parsed, nil
}

func newTransport(responseHeaderTimeout time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: outboundDialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          outboundMaxIdleConns,
		MaxIdleConnsPerHost:   outboundMaxIdleConnsPerHost,
		MaxConnsPerHost:       outboundMaxConnsPerHost,
		IdleConnTimeout:       outboundIdleConnTimeout,
		TLSHandshakeTimeout:   outboundTLSHandshakeTimeout,
		ExpectContinueTimeout: outboundExpectContinueTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
	}
}

func rejectRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

type modelTransports struct {
	stream http.RoundTripper
	unary  http.RoundTripper
}

type boundedTransport struct {
	base    modelTransports
	bedrock modelTransports
	limit   int64

	observeWait func(time.Duration)
}

type unaryRequestKey struct{}

// WithUnaryRequest marks a unary inference request bounded by its context.
func WithUnaryRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, unaryRequestKey{}, true)
}

type errorResponseReadKey struct{}

// TrackErrorResponseRead returns the read error from the current HTTP error response, if any.
func TrackErrorResponseRead(ctx context.Context) (context.Context, func() error) {
	readError := new(atomic.Pointer[error])
	return context.WithValue(ctx, errorResponseReadKey{}, readError), func() error {
		if err := readError.Load(); err != nil {
			return *err
		}
		return nil
	}
}

type bedrockRequestKey struct{}

type bedrockRequest struct {
	authority string
	mantleURL string
	stream    bool
	onSigned  func(http.Header)
}

// WithBedrockRequest marks one expected regional Converse operation.
func WithBedrockRequest(ctx context.Context, authority string, stream bool, onSigned func(http.Header)) context.Context {
	return context.WithValue(ctx, bedrockRequestKey{}, bedrockRequest{authority: authority, stream: stream, onSigned: onSigned})
}

// WithMantleRequest marks one expected regional Mantle Responses operation.
func WithMantleRequest(ctx context.Context, endpoint string, stream bool, onSigned func(http.Header)) context.Context {
	return context.WithValue(ctx, bedrockRequestKey{}, bedrockRequest{mantleURL: endpoint, stream: stream, onSigned: onSigned})
}

func (transport *boundedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	readError, _ := request.Context().Value(errorResponseReadKey{}).(*atomic.Pointer[error])
	if readError != nil {
		readError.Store(nil)
	}
	marker, bedrock := request.Context().Value(bedrockRequestKey{}).(bedrockRequest)
	base := transport.base
	if bedrock {
		if !marker.matches(request) {
			if request.Body != nil {
				_ = request.Body.Close()
			}
			return nil, errors.New("gateway outbound: unexpected Bedrock request")
		}
		if marker.onSigned != nil {
			marker.onSigned(request.Header)
		}
		request = request.Clone(request.Context())
		request.GetBody = nil
		base = transport.bedrock
	}
	roundTripper := base.stream
	if request.Context().Value(unaryRequestKey{}) == true {
		roundTripper = base.unary
	}
	if transport.observeWait != nil {
		var started time.Time
		var got atomic.Bool
		trace := &httptrace.ClientTrace{
			GetConn: func(string) { started = time.Now() },
			GotConn: func(httptrace.GotConnInfo) {
				got.Store(true)
				transport.observeWait(time.Since(started))
			},
		}
		request = request.WithContext(httptrace.WithClientTrace(request.Context(), trace))
		defer func() {
			// A request that gives up while queued never gets a connection, and
			// its wait is the longest one.
			if !got.Load() && !started.IsZero() {
				transport.observeWait(time.Since(started))
			}
		}()
	}
	response, err := roundTripper.RoundTrip(request)
	if err != nil {
		return response, err
	}
	mediaType, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	stream := mediaErr == nil && mediaType == eventStreamMediaType
	if bedrock {
		stream = marker.stream && response.StatusCode >= 200 && response.StatusCode < 300
		expectedType := awsEventStreamMediaType
		if marker.mantleURL != "" {
			expectedType = eventStreamMediaType
		}
		if stream && (mediaErr != nil || mediaType != expectedType) {
			if response.Body != nil {
				_ = response.Body.Close()
			}
			return nil, errors.New("gateway outbound: unexpected Bedrock stream media type")
		}
	}
	if response.Body != nil && !stream {
		body := &boundedBody{body: response.Body, remaining: transport.limit}
		if response.StatusCode >= http.StatusBadRequest {
			body.errorResponseRead = readError
		}
		response.Body = body
	}
	return response, nil
}

func (marker bedrockRequest) matches(request *http.Request) bool {
	u := request.URL
	if u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		request.Method != http.MethodPost || request.ContentLength <= 0 || request.Body == nil || request.Body == http.NoBody {
		return false
	}
	if marker.mantleURL != "" {
		return u.String() == marker.mantleURL
	}
	if u.Host != marker.authority {
		return false
	}
	escaped, ok := strings.CutPrefix(u.EscapedPath(), "/model/")
	if !ok {
		return false
	}
	model, operation, ok := strings.Cut(escaped, "/")
	if !ok || model == "" {
		return false
	}
	if marker.stream {
		return operation == "converse-stream"
	}
	return operation == "converse"
}

type boundedBody struct {
	body              io.ReadCloser
	remaining         int64
	overflow          bool
	errorResponseRead *atomic.Pointer[error]
}

func (body *boundedBody) Read(buffer []byte) (int, error) {
	n, err := body.read(buffer)
	if body.errorResponseRead != nil && err != nil && err != io.EOF {
		body.errorResponseRead.Store(&err)
	}
	return n, err
}

func (body *boundedBody) read(buffer []byte) (int, error) {
	if body.overflow {
		return 0, ErrResponseTooLarge
	}
	if len(buffer) == 0 {
		return 0, nil
	}
	if body.remaining > 0 {
		readBuffer := buffer
		if int64(len(readBuffer)) > body.remaining {
			readBuffer = readBuffer[:body.remaining]
		}
		n, err := body.body.Read(readBuffer)
		body.remaining -= int64(n)
		return n, err
	}
	var extra [1]byte
	n, err := body.body.Read(extra[:])
	if n > 0 {
		body.overflow = true
		_ = body.body.Close()
		return 0, ErrResponseTooLarge
	}
	return 0, err
}

func (body *boundedBody) Close() error {
	return body.body.Close()
}
