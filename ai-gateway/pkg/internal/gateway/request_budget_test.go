package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGateway_ProviderResponseHeaderWait(t *testing.T) {
	backend := (&fakeAnthropic{}).handler()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(12 * time.Second):
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": modelCatalog(upstream.URL, false), "GF_PLUGIN_INFERENCE_REQUEST_BUDGET": "30s",
	}})
	auth := accessToken(h.serviceToken(t, testInternalService))
	const body = `{"model":"public","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`

	t.Run("unary succeeds", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		status, response := do(t, chatRequest(t, h.url("v1/messages"), body, auth).WithContext(ctx))
		require.Equal(t, http.StatusOK, status, response)
		assert.Contains(t, response, `"text":"hello"`)
	})
	t.Run("stream times out at the header wait", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, 10*time.Second, config.ProviderResponseHeaderTimeout)
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		stream := strings.TrimSuffix(body, "}") + `,"stream":true}`
		start := time.Now()
		status, response := do(t, chatRequest(t, h.url("v1/messages"), stream, auth).WithContext(ctx))
		elapsed := time.Since(start)
		require.Equal(t, http.StatusGatewayTimeout, status, "after %s: %s", elapsed, response)
		assert.JSONEq(t, `{"type":"error","error":{"type":"timeout_error","message":"request timed out"}}`, response)
		assert.GreaterOrEqual(t, elapsed, 10*time.Second)
		assert.NotContains(t, h.metrics(t), `grafana_ai_gateway_inference_terminations_total{reason="budget_exhausted"}`)
	})
}

func TestGateway_InferenceRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		name            string
		upstreamHeaders bool
		streaming       bool
		cancel          bool
		status          int
	}{
		{name: "unary response headers stall", status: http.StatusGatewayTimeout},
		{name: "unary response body stalls", upstreamHeaders: true, status: http.StatusGatewayTimeout},
		{name: "stream setup stalls", streaming: true, status: http.StatusGatewayTimeout},
		{name: "caller cancels first", upstreamHeaders: true, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.upstreamHeaders {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
					_ = http.NewResponseController(w).Flush()
				}
				close(started)
				select {
				case <-r.Context().Done():
					close(stopped)
				case <-release:
				}
			}))
			t.Cleanup(upstream.Close)
			defer close(release)
			budget := "500ms"
			if tc.cancel {
				budget = "10s"
			}
			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{
				env: map[string]string{"GF_PLUGIN_INFERENCE_REQUEST_BUDGET": budget, "GF_PLUGIN_MODEL_CATALOG": modelCatalog(upstream.URL, false)},
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			auth := accessToken(h.serviceToken(t, testInternalService))
			req := languageRequest(t, ctx, h.url("language-model"), unaryBody, tc.streaming, auth)
			if tc.cancel {
				go func() {
					select {
					case <-started:
						cancel()
					case <-ctx.Done():
					}
				}()
				response, err := http.DefaultClient.Do(req)
				if response != nil {
					_ = response.Body.Close()
				}
				require.ErrorIs(t, err, context.Canceled)
			} else {
				status, body := do(t, req)
				assert.Equal(t, tc.status, status)
				assert.Contains(t, body, `"code":"timeout"`)
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("upstream call did not stop")
			}
			reason := "budget_exhausted"
			if tc.cancel {
				reason = "canceled"
			}
			require.Eventually(t, func() bool {
				return strings.Contains(h.metrics(t), `grafana_ai_gateway_inference_terminations_total{reason="`+reason+`"} 1`) &&
					(tc.cancel || strings.Contains(h.logs.String(), `"reason":"`+reason+`"`))
			}, time.Second, 10*time.Millisecond)
		})
	}

	t.Run("large Anthropic unary token budget without host deadline", func(t *testing.T) {
		h := newHarness(t, platformhost.TopologyCloud)
		auth := accessToken(h.serviceToken(t, testInternalService))
		body := strings.Replace(unaryBody, `"maxOutputTokens":16`, `"maxOutputTokens":24000`, 1)
		status, response := do(t, languageRequest(t, t.Context(), h.url("language-model"), body, false, auth))
		assert.Equal(t, http.StatusOK, status, response)
		assert.Equal(t, int32(1), h.anthropic.requests.Load())
		recorded := h.anthropic.recorded()
		require.NotEmpty(t, recorded)
		assert.Contains(t, recorded[0], `"max_tokens":24000`)
	})
}

func TestGateway_StreamHeadersThroughRouteRPC(t *testing.T) {
	for _, tc := range []struct {
		route   string
		body    string
		finish  string
		timeout string
	}{
		{"v1/chat/completions", `{"model":"public","messages":[{"role":"user","content":"hello"}],"stream":true}`, "data: [DONE]\n\n", "data: " + `{"error":{"message":"request timed out","type":"server_error","param":null,"code":"timeout"}}` + "\n\n"},
		{"v1/messages", `{"model":"public","max_tokens":16,"messages":[{"role":"user","content":"hello"}],"stream":true}`, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", "event: error\ndata: " + `{"type":"error","error":{"type":"timeout_error","message":"request timed out"}}` + "\n\n"},
	} {
		for _, budget := range []string{"", "500ms"} {
			name := "normal finish"
			if budget != "" {
				name = "budget expiry"
			}
			t.Run(tc.route+"/"+name, func(t *testing.T) {
				release := make(chan struct{})
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(http.StatusOK)
					_ = http.NewResponseController(w).Flush()
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					_, _ = io.WriteString(w, "data: "+`{"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"backend-private","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":null}]}`+"\n\n"+
						"data: "+`{"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"backend-private","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
				}))
				t.Cleanup(upstream.Close)
				catalog := strings.Replace(modelCatalog(upstream.URL+"/v1", false), "type: anthropic", "type: openai-compatible", 1)
				h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
					"GF_PLUGIN_MODEL_CATALOG": catalog, "GF_PLUGIN_INFERENCE_REQUEST_BUDGET": budget,
				}})
				auth := accessToken(h.serviceToken(t, testInternalService))
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				req := chatRequest(t, h.url(tc.route), tc.body, auth).WithContext(ctx)
				response, err := http.DefaultClient.Do(req)
				require.NoError(t, err, "headers must arrive before the upstream starts the body")
				defer func() { _ = response.Body.Close() }()
				assert.Equal(t, http.StatusOK, response.StatusCode)
				assert.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))
				if budget == "" {
					close(release)
				}
				body, err := io.ReadAll(response.Body)
				require.NoError(t, err)
				if budget == "" {
					assert.True(t, strings.HasSuffix(string(body), "\n\n"+tc.finish), "missing final success frame in %q", body)
				} else {
					assert.Equal(t, tc.timeout, string(body))
				}
			})
		}
	}
}
