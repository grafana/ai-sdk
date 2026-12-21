package nativeproxy

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStart_ReverseProxyStreamsResponseUnderLoad verifies that a ReverseProxy
// handler can stream a response while the forwarded request body is still
// being written. Without full duplex on the tunneled HTTP/1 server, writing
// response headers closes the unread inbound body and cuts off the stream.
func TestStart_ReverseProxyStreamsResponseUnderLoad(t *testing.T) {
	const (
		workers           = 16
		requestsPerWorker = 125
		requestBody       = `{"model":"team","max_tokens":16,"messages":[{"role":"user","content":"hi"}],"stream":true}`
		gatewayAuthority  = "api.anthropic.com:443"
		messagesEndpoint  = "https://api.anthropic.com/v1/messages"
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "event: message_start\ndata: {}\n\n")
		flusher.Flush()
		_, _ = io.WriteString(w, "event: message_stop\ndata: {}\n\n")
		flusher.Flush()
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	proxy, err := Start(gatewayAuthority, &httputil.ReverseProxy{
		Rewrite:       func(request *httputil.ProxyRequest) { request.SetURL(target) },
		FlushInterval: -1,
	}, "127.0.0.1")
	require.NoError(t, err)
	defer proxy.Close()

	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate.Leaf)
	proxyURL, err := url.Parse(proxy.URL)
	require.NoError(t, err)

	var stop atomic.Bool
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			client := &http.Client{
				Timeout: 5 * time.Second,
				Transport: &http.Transport{
					Proxy: http.ProxyURL(proxyURL),
					TLSClientConfig: &tls.Config{
						MinVersion: tls.VersionTLS12,
						RootCAs:    roots,
					},
				},
			}
			defer client.CloseIdleConnections()
			for attempt := range requestsPerWorker {
				if stop.Load() {
					return
				}
				request, err := http.NewRequest(http.MethodPost, messagesEndpoint, strings.NewReader(requestBody))
				if err != nil {
					errCh <- fmt.Errorf("worker %d attempt %d: new request: %w", worker, attempt, err)
					stop.Store(true)
					return
				}
				request.Header.Set("Content-Type", "application/json")
				response, err := client.Do(request)
				if err != nil {
					errCh <- fmt.Errorf("worker %d attempt %d: %w", worker, attempt, err)
					stop.Store(true)
					return
				}
				data, readErr := io.ReadAll(response.Body)
				_ = response.Body.Close()
				if readErr != nil {
					errCh <- fmt.Errorf("worker %d attempt %d: read response: %w (partial %q)", worker, attempt, readErr, data)
					stop.Store(true)
					return
				}
				if response.StatusCode != http.StatusOK || !strings.Contains(string(data), "event: message_stop") {
					errCh <- fmt.Errorf("worker %d attempt %d: status %d body %q", worker, attempt, response.StatusCode, data)
					stop.Store(true)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errCh)
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	require.Empty(t, errs, "nativeproxy cut off streamed responses")
}
