package gateway

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	collectormetric "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

const recordingEvalService = "eval-service-canary"

const recordingWriteToken = "dummy-recording-write-canary"

type recordingReceiver struct {
	mu             sync.Mutex
	spans          map[string][]*tracepb.Span
	metrics        map[string][]string
	durations      map[string]map[string]uint64
	catalogMetrics map[string][]*metricspb.Metric
	reads          map[string]int
	operatorIDs    []string
}

func recordingTLS(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	s.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func (r *recordingReceiver) receiver(t *testing.T, user string) *httptest.Server {
	return recordingTLS(t, func(w http.ResponseWriter, req *http.Request) {
		name, password, ok := req.BasicAuth()
		assert.True(t, ok)
		assert.Equal(t, user, name)
		assert.Equal(t, recordingWriteToken, password)
		body, err := io.ReadAll(req.Body)
		if !assert.NoError(t, err) {
			return
		}
		for _, private := range []string{"canary", "hello", "firstsecond", routeCatalogKey, "backend-private", providerSecret, "claude-request", endpointCatalogKey, routeCatalogKey} {
			assert.NotContains(t, string(body), private)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		switch req.URL.Path {
		case "/otlp/v1/traces":
			var payload collectortrace.ExportTraceServiceRequest
			if !assert.NoError(t, proto.Unmarshal(body, &payload)) {
				return
			}
			for _, resource := range payload.ResourceSpans {
				assert.Empty(t, resource.GetResource().GetAttributes())
				for _, scope := range resource.ScopeSpans {
					r.spans[user] = append(r.spans[user], scope.Spans...)
				}
			}
		case "/otlp/v1/metrics":
			var payload collectormetric.ExportMetricsServiceRequest
			if !assert.NoError(t, proto.Unmarshal(body, &payload)) {
				return
			}
			for _, resource := range payload.ResourceMetrics {
				for _, scope := range resource.ScopeMetrics {
					for _, m := range scope.Metrics {
						r.metrics[user] = append(r.metrics[user], m.Name)
						if strings.HasPrefix(m.Name, "grafana.gateway.catalog.") {
							r.catalogMetrics[user] = append(r.catalogMetrics[user], m)
						}
						for _, point := range m.GetHistogram().GetDataPoints() {
							class := ""
							for _, attr := range point.Attributes {
								assert.Contains(t, []string{"gen_ai.token.type", "gen_ai.operation.name", "error.type"}, attr.Key)
								if attr.Key == "error.type" {
									class = attr.Value.GetStringValue()
								}
							}
							if m.Name == "gen_ai.client.operation.duration" {
								if r.durations[user] == nil {
									r.durations[user] = make(map[string]uint64)
								}
								r.durations[user][class] = point.Count
							}
						}
					}
				}
			}
		default:
			t.Errorf("unexpected OTLP path %q", req.URL.Path)
		}
		if user == "5" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	})
}

func newRecordingHarness(t *testing.T, operatorEnabled bool) (*harness, *recordingReceiver) {
	t.Helper()
	return newRecordingHarnessWithOtherStacks(t, operatorEnabled, http.StatusNotFound)
}

func newRecordingHarnessWithOtherStacks(t *testing.T, operatorEnabled bool, settingsStatus int) (*harness, *recordingReceiver) {
	t.Helper()
	r := &recordingReceiver{spans: map[string][]*tracepb.Span{}, metrics: map[string][]string{}, durations: map[string]map[string]uint64{}, catalogMetrics: map[string][]*metricspb.Metric{}, reads: map[string]int{}}
	origins := map[string]string{}
	var allowed []string
	for _, user := range []string{"1", "2", "5"} {
		s := r.receiver(t, user)
		origins[user] = s.URL
		allowed = append(allowed, s.URL)
	}
	router := recordingTLS(t, func(w http.ResponseWriter, req *http.Request) {
		ns := strings.Split(req.URL.Path, "/")[5]
		assert.Equal(t, "Bearer settings-"+ns, req.Header.Get("Authorization"))
		r.mu.Lock()
		r.reads[ns]++
		r.mu.Unlock()
		if ns == "stacks-4" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		id := strings.TrimPrefix(ns, "stacks-")
		if _, exists := origins[id]; !exists && id != "3" {
			w.WriteHeader(settingsStatus)
			switch settingsStatus {
			case http.StatusNotFound:
				_, _ = io.WriteString(w, `{"kind":"Status","code":404,"reason":"NotFound","details":{"group":"grafana-agento11y-app","kind":"app","name":"instance"}}`)
			case http.StatusOK:
				_, _ = io.WriteString(w, `{"kind":"Settings","spec":{"enabled":false}}`)
			}
			return
		}
		_, _ = fmt.Fprintf(w, `{"kind":"Settings","metadata":{"namespace":%q,"name":"instance"},"spec":{"enabled":%t,"jsonData":{"tenantId":%q,"grafana_instance_id":%s,"otlpGatewayUrl":%q}}}`, ns, id != "3", id, id, origins[id])
	})
	signer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var exchange authn.TokenExchangeRequest
		if !assert.NoError(t, json.NewDecoder(req.Body).Decode(&exchange)) {
			return
		}
		assert.Equal(t, "Bearer read-canary", req.Header.Get("Authorization"))
		assert.Empty(t, exchange.SubjectToken)
		_, _ = fmt.Fprintf(w, `{"data":{"token":%q}}`, "settings-"+exchange.Namespace)
	}))
	t.Cleanup(signer.Close)
	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		assert.Equal(t, "Bearer operator-canary", req.Header.Get("Authorization"))
		var data struct {
			Generations []struct {
				ID string `json:"id"`
			} `json:"generations"`
		}
		if !assert.NoError(t, json.NewDecoder(req.Body).Decode(&data)) {
			return
		}
		results := make([]map[string]any, 0, len(data.Generations))
		r.mu.Lock()
		for _, g := range data.Generations {
			r.operatorIDs = append(r.operatorIDs, g.ID)
			results = append(results, map[string]any{"generation_id": g.ID, "accepted": true})
		}
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(operator.Close)
	dir := t.TempDir()
	cert := filepath.Join(dir, "router.pem")
	require.NoError(t, os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: endpointCertificate.Leaf.Raw}), 0600))
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
		"GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN":              recordingWriteToken,
		"GF_PLUGIN_CUSTOMER_TELEMETRY_SIGIL_EVAL_SERVICE": recordingEvalService,
		"GF_PLUGIN_CUSTOMER_TELEMETRY_OTLP_ORIGINS":       strings.Join(allowed, ","),
		plugin.EnvVarAPIAccessRouterURL:                   router.URL,
		plugin.EnvVarAPIAccessCAFile:                      cert,
		plugin.EnvVarAPIAccessTokenExchangeURL:            signer.URL + "/v1/sign-access-token",
		plugin.EnvVarAPIAccessCAPToken:                    "read-canary",
		"GF_PLUGIN_AGENTO11Y_ENABLED":                     strconv.FormatBool(operatorEnabled),
		"GF_PLUGIN_AGENTO11Y_PROTOCOL":                    "http",
		"GF_PLUGIN_AGENTO11Y_TLS":                         "false",
		"GF_PLUGIN_AGENTO11Y_ENDPOINT":                    operator.URL,
		"GF_PLUGIN_AGENTO11Y_TOKEN":                       "operator-canary",
	}})
	useNativeAnthropic(t, h.anthropic)
	require.NotNil(t, h.gateway.sinks.customer)
	return h, r
}

func flushRecording(t *testing.T, h *harness, id string) {
	t.Helper()
	ns := "stacks-" + id
	var claims authn.Claims[authn.AccessTokenClaims]
	claims.Rest.Namespace = ns
	claims.Rest.Actor = &authn.ActorClaims{IDTokenClaims: authn.IDTokenClaims{Type: types.TypeUser, Identifier: "flush"}}
	stack, err := customertelemetry.StackFromCaller((auth.AccessPolicy{Mode: auth.AccessModeCloud}).Decide(authn.NewAccessTokenAuthInfo(claims), ns))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tl, _, err := h.gateway.sinks.customer.Generations.Acquire(ctx, stack)
	require.NoError(t, err)
	defer tl.Release()
	require.NoError(t, tl.Value().ForceFlush(ctx))
	ml, _, err := h.gateway.sinks.customer.Metrics.Acquire(ctx, stack)
	require.NoError(t, err)
	defer ml.Release()
	require.NoError(t, ml.Value().ForceFlush(ctx))
}

const recordingBYOKBody = `{"prompt":[{"role":"user","content":[{"type":"text","text":"prompt-canary"}]}],"maxOutputTokens":16,"providerOptions":{"gateway":{"byok":{"anthropic":[{"apiKey":"` + endpointCatalogKey + `"}]}}}}`

func recordingBYOKRequest(t *testing.T, h *harness, ns string, stream bool) *http.Request {
	t.Helper()
	route := strings.Replace(h.url("language-model"), testNamespace, ns, 1)
	user := bearer(h.host.AddServiceAccount("identity-canary", ns))
	return catalogLanguageRequest(t, route, "anthropic/claude-request", recordingBYOKBody, stream, user)
}

func TestGateway_SigilEvalCatalogSkipsCustomerRecording(t *testing.T) {
	h, recv := newRecordingHarness(t, true)
	h.createTeamCatalog(t)
	call := func(auth credential) {
		t.Helper()
		req := chatRequest(t, h.catalogURL("v1/chat/completions"), `{"model":"team","max_completion_tokens":16,"messages":[{"role":"user","content":"hello"}]}`, auth)
		status, body := do(t, req)
		require.Equal(t, http.StatusOK, status, body)
		require.Contains(t, body, "hello")
	}
	interactive := accessToken(h.onBehalfOf(t, recordingEvalService, types.TypeUser, "editor"))
	worker := accessToken(h.serviceToken(t, recordingEvalService))
	call(interactive)
	call(worker)
	recv.mu.Lock()
	assert.Empty(t, recv.reads, "neither judge should trigger settings discovery")
	recv.mu.Unlock()

	// The same user, catalog and model through a different service must still record.
	call(accessToken(h.onBehalfOf(t, "other-service", types.TypeUser, "editor")))
	call(interactive)
	call(worker)
	flushRecording(t, h, "1")
	require.Eventually(t, func() bool {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return len(recv.operatorIDs) == 5
	}, 8*time.Second, 10*time.Millisecond)
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Len(t, recv.spans["1"], 1)
	assert.Equal(t, map[string]uint64{"": 1}, recv.durations["1"])
	points := collectCatalogPoints(t, recv.catalogMetrics["1"])
	assert.Equal(t, int64(1), points[catalogPoint{"grafana.gateway.catalog.call.count", testCatalogName, 1, "selected"}])
}

func TestGateway_ConfiguredCallsSkipCustomerRecording(t *testing.T) {
	h, recv := newRecordingHarness(t, true)
	internal := accessToken(h.serviceToken(t, testInternalService))
	configured := func() {
		for _, stream := range []bool{false, true} {
			req := languageRequest(t, t.Context(), h.url("language-model"), unaryBody, stream, internal)
			status, body := do(t, req)
			require.Equal(t, http.StatusOK, status, body)
			if stream {
				assert.Contains(t, body, "second")
			} else {
				assert.Contains(t, body, "hello")
			}
		}
	}
	configured()
	recv.mu.Lock()
	assert.Empty(t, recv.reads, "configured calls must not trigger discovery")
	recv.mu.Unlock()

	status, body := do(t, recordingBYOKRequest(t, h, testNamespace, false))
	require.Equal(t, http.StatusOK, status, body)
	configured()
	flushRecording(t, h, "1")
	require.Eventually(t, func() bool {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return len(recv.operatorIDs) == 5
	}, 8*time.Second, 10*time.Millisecond)
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Equal(t, 1, recv.reads[testNamespace])
	assert.Equal(t, 1, len(recv.spans["1"]), "only the BYOK call emits a customer generation")
	assert.NotContains(t, recv.metrics["1"], "gen_ai.client.time_to_first_token")
	assert.Equal(t, map[string]uint64{"": 1}, recv.durations["1"])
}

func TestGateway_CustomerRecording(t *testing.T) {
	h, recv := newRecordingHarness(t, true)
	request := func(ctx context.Context, id string, stream bool) *http.Request {
		req := recordingBYOKRequest(t, h, "stacks-"+id, stream).WithContext(ctx)
		req.Header.Set("traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-00")
		return req
	}
	unary := request(t.Context(), "1", false)
	bUser := bearer(h.host.AddServiceAccount("identity-canary", "stacks-2"))
	stream := byokRequest(t, h, []any{map[string]any{"apiKey": endpointCatalogKey}}, true, bUser)
	stream.URL.Path = strings.Replace(stream.URL.Path, testNamespace, "stacks-2", 1)
	unaryDone := make(chan struct{})
	go func() {
		defer close(unaryDone)
		resp, err := http.DefaultClient.Do(unary)
		if !assert.NoError(t, err) {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		assert.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Contains(t, string(body), "hello")
	}()
	status, body := do(t, stream)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "second")
	<-unaryDone
	assert.Contains(t, strings.Join(h.anthropic.recorded(), " "), "prompt-canary")
	assert.Contains(t, strings.Join(h.anthropic.recorded(), " "), endpointCatalogKey)
	h.createTeamCatalog(t)
	catalogUser := bearer(h.host.AddServiceAccount("catalog-user-canary", testNamespace))
	status, body = do(t, chatRequest(t, h.catalogURL("v1/chat/completions"), `{"model":"team","max_completion_tokens":16,"messages":[{"role":"user","content":"catalog-prompt-canary"}]}`, catalogUser))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, "hello")
	for _, id := range []string{"3", "4", "5"} {
		status, body = do(t, request(t.Context(), id, false))
		require.Equal(t, http.StatusOK, status, body)
		assert.Contains(t, body, "hello")
	}
	assert.Contains(t, h.logs.String(), "customer telemetry settings unavailable")
	flushRecording(t, h, "5")
	assert.Contains(t, h.logs.String(), "customer telemetry write rejected")
	status, body = do(t, request(t.Context(), "5", false))
	require.Equal(t, http.StatusOK, status, body)

	h.anthropic.failModel.Store("claude-request")
	h.anthropic.failMessage.Store("failure-canary")
	for _, streaming := range []bool{false, true} {
		status, body = do(t, request(t.Context(), "1", streaming))
		assert.True(t, status >= 400 || strings.Contains(body, "error"))
	}
	h.anthropic.failModel.Store("")
	release := h.anthropic.hold()
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resp, err := http.DefaultClient.Do(request(ctx, "1", true))
	require.NoError(t, err)
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		if strings.Contains(line, "first") {
			break
		}
	}
	cancel()
	_ = resp.Body.Close()
	select {
	case <-h.anthropic.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("native stream still running")
	}
	require.Eventually(t, func() bool {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return len(recv.operatorIDs) == 10
	}, 8*time.Second, 10*time.Millisecond)
	flushRecording(t, h, "1")
	flushRecording(t, h, "2")
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Equal(t, map[string]uint64{"": 2, "provider_error": 2, "canceled": 1}, recv.durations["1"])
	require.Len(t, recv.spans["1"], 5)
	require.Len(t, recv.spans["2"], 1)
	require.Len(t, recv.spans["5"], 1)
	assert.Empty(t, recv.metrics["3"])
	assert.Empty(t, recv.metrics["4"])
	assert.Equal(t, 1, recv.reads["stacks-3"])
	assert.Equal(t, 1, recv.reads["stacks-4"])
	assert.Empty(t, recv.spans["3"])
	assert.Empty(t, recv.spans["4"])
	seen := map[string]bool{}
	correlation := map[string]bool{}
	var failures, byok, catalogs int
	for _, id := range []string{"1", "2"} {
		assert.Equal(t, 1, recv.reads["stacks-"+id])
		assert.Contains(t, recv.metrics[id], "gen_ai.client.token.usage")
		assert.Contains(t, recv.metrics[id], "gen_ai.client.operation.duration")
		for _, span := range recv.spans[id] {
			attrs := map[string]*commonpb.AnyValue{}
			for _, attr := range span.Attributes {
				attrs[attr.Key] = attr.Value
			}
			assert.Equal(t, "true", attrs["agento11y.record"].GetStringValue())
			wantMetadata := `{"agento11y.sdk.content_capture_mode":"metadata_only"}`
			if attrs["gen_ai.request.model"].GetStringValue() == "catalog" {
				wantMetadata = `{"agento11y.sdk.content_capture_mode":"metadata_only","gateway.catalog":"team","gateway.candidate.position":1,"gateway.candidate.provider_instance":"claude","gateway.candidate.model":"claude-sonnet"}`
			}
			assert.JSONEq(t, wantMetadata, attrs["agento11y.generation.metadata"].GetStringValue())
			gen := attrs["agento11y.generation.id"].GetStringValue()
			assert.NotEmpty(t, gen)
			assert.False(t, seen[gen])
			seen[gen] = true
			conv := attrs["gen_ai.conversation.id"].GetStringValue()
			assert.NotEmpty(t, conv)
			assert.False(t, correlation[conv])
			correlation[conv] = true
			assert.NotContains(t, recv.operatorIDs, gen)
			assert.Len(t, span.TraceId, 16)
			assert.Len(t, span.SpanId, 8)
			assert.Empty(t, span.ParentSpanId)
			assert.Empty(t, span.Events)
			assert.Empty(t, span.Links)
			assert.Empty(t, span.Status.GetMessage())
			if id == "2" {
				assert.Equal(t, "byok", attrs["gen_ai.request.model"].GetStringValue())
				assert.Equal(t, int64(2), attrs["gen_ai.usage.output_tokens"].GetIntValue())
				assert.True(t, attrs["gen_ai.request.stream"].GetBoolValue())
				reasons := attrs["gen_ai.response.finish_reasons"].GetArrayValue().GetValues()
				require.Len(t, reasons, 1)
				assert.Equal(t, "stop", reasons[0].GetStringValue())
			} else {
				switch attrs["gen_ai.request.model"].GetStringValue() {
				case "catalog":
					catalogs++
				case "byok":
					byok++
				default:
					t.Error("unexpected customer model")
				}
				if span.Status.GetCode() == tracepb.Status_STATUS_CODE_ERROR {
					failures++
					assert.Equal(t, "provider_call_error", attrs["error.type"].GetStringValue())
					assert.NotEmpty(t, attrs["error.category"].GetStringValue())
				} else {
					assert.Equal(t, int64(1), attrs["gen_ai.usage.output_tokens"].GetIntValue())
				}
			}
		}
	}
	assert.Equal(t, 3, failures)
	assert.Equal(t, 4, byok)
	assert.Equal(t, 1, catalogs)
	assert.Contains(t, recv.metrics["2"], "gen_ai.client.time_to_first_token")
}

func TestGateway_CustomerRecordingWithOperatorDisabled(t *testing.T) {
	h, recv := newRecordingHarness(t, false)
	body := `{"model":"team","messages":[{"role":"user","content":"prompt-canary"}],"stream":true,"max_completion_tokens":16}`
	wrong, err := h.host.ServiceToken(testInternalService, "stacks-2")
	require.NoError(t, err)
	h.createTeamCatalog(t)
	route := h.catalogURL("v1/chat/completions")
	status, _ := do(t, chatRequest(t, route, body, accessToken(wrong)))
	assert.GreaterOrEqual(t, status, 400)
	recv.mu.Lock()
	assert.Empty(t, recv.reads)
	recv.mu.Unlock()
	status, response := do(t, chatRequest(t, route, body, accessToken(h.serviceToken(t, testInternalService))))
	require.Equal(t, http.StatusOK, status, response)
	assert.Contains(t, response, "[DONE]")
	flushRecording(t, h, "1")
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Len(t, recv.spans["1"], 1)
	assert.Empty(t, recv.operatorIDs)
}

type recordingStreamResponse struct {
	*httptest.ResponseRecorder
	first chan struct{}
	once  sync.Once
}

func (w *recordingStreamResponse) Write(data []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(data)
	if strings.Contains(string(data), "first") {
		w.once.Do(func() { close(w.first) })
	}
	return n, err
}

func TestGateway_CustomerStreamCancellationClasses(t *testing.T) {
	h, receiver := newRecordingHarness(t, false)
	flushRecording(t, h, "1")
	release := h.anthropic.hold()
	defer close(release)
	start := func(deadline bool) (*recordingStreamResponse, context.CancelFunc, <-chan struct{}) {
		req := bodyLanguageRequest(bodyBYOKCaller, strings.NewReader(recordingBYOKBody))
		req.Header.Set(providerv4.HeaderModelID, "anthropic/claude-request")
		req.Header.Set(providerv4.HeaderStreaming, "true")
		var ctx context.Context
		var cancel context.CancelFunc
		if deadline {
			ctx, cancel = context.WithTimeout(req.Context(), 2*time.Second)
		} else {
			ctx, cancel = context.WithCancel(req.Context())
		}
		w := &recordingStreamResponse{ResponseRecorder: httptest.NewRecorder(), first: make(chan struct{})}
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.gateway.Handler().ServeHTTP(w, req.WithContext(ctx))
		}()
		return w, cancel, done
	}
	explicit, cancel, done := start(false)
	defer cancel()
	timed, cleanup, expired := start(true)
	defer cleanup()
	for _, w := range []*recordingStreamResponse{explicit, timed} {
		select {
		case <-w.first:
		case <-time.After(4 * time.Second):
			t.Fatal("stream did not return first delta")
		}
	}
	cancel()
	for _, ended := range []<-chan struct{}{done, expired} {
		select {
		case <-ended:
		case <-time.After(4 * time.Second):
			t.Fatal("stream did not terminate")
		}
	}
	require.Equal(t, http.StatusOK, explicit.Code)
	require.Equal(t, http.StatusOK, timed.Code)
	require.Eventually(t, func() bool {
		flushRecording(t, h, "1")
		receiver.mu.Lock()
		defer receiver.mu.Unlock()
		return len(receiver.spans["1"]) == 2
	}, 4*time.Second, 20*time.Millisecond)
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	assert.Equal(t, map[string]uint64{"canceled": 1, "timeout": 1}, receiver.durations["1"])
}

func TestGateway_CustomerRecordingAtCacheCapacity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		settingsStatus int
		canAdmit       bool
	}{
		{"settings absent", http.StatusNotFound, true},
		{"settings disabled", http.StatusOK, true},
		{"settings unavailable", http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, recv := newRecordingHarnessWithOtherStacks(t, false, tc.settingsStatus)
			for i := range 64 {
				ns := fmt.Sprintf("stacks-%d", 100+i)
				status, body := do(t, recordingBYOKRequest(t, h, ns, false))
				require.Equal(t, http.StatusOK, status, body)
			}
			status, body := do(t, recordingBYOKRequest(t, h, testNamespace, false))
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, "hello")
			metrics := h.metrics(t)
			const omitted = `grafana_ai_gateway_customer_recording_omissions_total{reason="cache_capacity",signal="all"}`
			recv.mu.Lock()
			reads := recv.reads[testNamespace]
			recv.mu.Unlock()
			if !tc.canAdmit {
				assert.Contains(t, metrics, omitted+" 1")
				assert.Zero(t, reads)
				return
			}
			require.Equal(t, 1, reads, "first call must discover settings")
			assert.NotContains(t, metrics, omitted)
			flushRecording(t, h, "1")
			recv.mu.Lock()
			defer recv.mu.Unlock()
			require.Len(t, recv.spans["1"], 1)
			spanAttrs := map[string]string{}
			for _, attr := range recv.spans["1"][0].Attributes {
				spanAttrs[attr.Key] = attr.Value.GetStringValue()
			}
			assert.Equal(t, "true", spanAttrs["agento11y.record"])
			assert.NotEmpty(t, spanAttrs["agento11y.generation.id"])
			assert.Equal(t, map[string]uint64{"": 1}, recv.durations["1"])
		})
	}
}

func TestGateway_CustomerImmediateErrorClasses(t *testing.T) {
	h, receiver := newRecordingHarness(t, false)
	var status atomic.Int32
	useNativeAnthropicHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"private-failure-canary"}}`)
	}))
	user := bearer(h.host.AddServiceAccount("user-canary", testNamespace))
	for _, code := range []int{http.StatusTooManyRequests, http.StatusRequestTimeout} {
		status.Store(int32(code))
		req := byokRequest(t, h, []any{map[string]any{"apiKey": endpointCatalogKey}}, false, user)
		got, _ := do(t, req)
		assert.GreaterOrEqual(t, got, 400)
	}
	flushRecording(t, h, "1")
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	assert.Equal(t, map[string]uint64{"rate_limited": 1, "timeout": 1}, receiver.durations["1"])
}
