//go:debug x509usefallbackroots=1

package gateway

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/test/nativeproxy"
)

const (
	testBedrockHost = "bedrock-runtime.us-east-2.amazonaws.com"
	testMantleEast1 = "bedrock-mantle.us-east-1.api.aws"
	testMantleEast2 = "bedrock-mantle.us-east-2.api.aws"
)

var nativeTarget struct {
	mu      sync.Mutex
	target  http.Handler
	vertex  http.Handler
	bedrock http.Handler
	mantle  http.Handler
}

func useNativeAnthropic(t *testing.T, fake *fakeAnthropic) {
	t.Helper()
	useNativeAnthropicHandler(t, fake.server.Config.Handler)
}

func useNativeAnthropicURL(t *testing.T, rawURL string) {
	t.Helper()
	target, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	useNativeAnthropicHandler(t, &httputil.ReverseProxy{Rewrite: func(request *httputil.ProxyRequest) {
		request.SetURL(target)
	}, FlushInterval: -1})
}

func useNativeAnthropicHandler(t *testing.T, target http.Handler) {
	t.Helper()
	nativeTarget.mu.Lock()
	nativeTarget.target = target
	nativeTarget.mu.Unlock()
	t.Cleanup(func() {
		nativeTarget.mu.Lock()
		nativeTarget.target = nil
		nativeTarget.mu.Unlock()
	})
}

func useNativeVertexHandler(t *testing.T, target http.Handler) {
	t.Helper()
	nativeTarget.mu.Lock()
	nativeTarget.vertex = target
	nativeTarget.mu.Unlock()
	t.Cleanup(func() {
		nativeTarget.mu.Lock()
		nativeTarget.vertex = nil
		nativeTarget.mu.Unlock()
	})
}

func useNativeBedrockHandler(t *testing.T, target http.Handler) {
	t.Helper()
	nativeTarget.mu.Lock()
	nativeTarget.bedrock = target
	nativeTarget.mu.Unlock()
	t.Cleanup(func() {
		nativeTarget.mu.Lock()
		nativeTarget.bedrock = nil
		nativeTarget.mu.Unlock()
	})
}

func useNativeMantleHandler(t *testing.T, target http.Handler) {
	t.Helper()
	nativeTarget.mu.Lock()
	nativeTarget.mantle = target
	nativeTarget.mu.Unlock()
	t.Cleanup(func() {
		nativeTarget.mu.Lock()
		nativeTarget.mantle = nil
		nativeTarget.mu.Unlock()
	})
}

var endpointCertificate tls.Certificate

func TestMain(m *testing.M) {
	authorities := []string{"api.anthropic.com:443", "oauth2.googleapis.com:443", "us-east5-aiplatform.googleapis.com:443", "aiplatform.googleapis.com:443", testBedrockHost + ":443", testMantleEast1 + ":443", testMantleEast2 + ":443"}
	proxy, err := nativeproxy.StartAuthorities(authorities, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nativeTarget.mu.Lock()
		var target http.Handler
		switch r.Host {
		case "api.anthropic.com":
			target = nativeTarget.target
		case testBedrockHost:
			target = nativeTarget.bedrock
		case testMantleEast1, testMantleEast2:
			target = nativeTarget.mantle
		default:
			target = nativeTarget.vertex
		}
		nativeTarget.mu.Unlock()
		if target == nil {
			http.Error(w, "test provider is not configured", http.StatusBadGateway)
			return
		}
		target.ServeHTTP(w, r)
	}), "localhost", "127.0.0.1")
	if err != nil {
		fmt.Fprintln(os.Stderr, "native proxy:", err)
		os.Exit(1)
	}
	roots := x509.NewCertPool()
	endpointCertificate = proxy.Certificate
	roots.AddCert(proxy.Certificate.Leaf)
	x509.SetFallbackRoots(roots)
	if err := os.Setenv("HTTPS_PROXY", proxy.URL); err != nil {
		fmt.Fprintln(os.Stderr, "native proxy:", err)
		os.Exit(1)
	}
	code := m.Run()
	proxy.Close()
	os.Exit(code)
}
