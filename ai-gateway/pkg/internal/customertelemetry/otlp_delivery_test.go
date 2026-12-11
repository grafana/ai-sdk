package customertelemetry

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/grafana/agento11y/go/otelgenai"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	collectormetric "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

const testWriteToken = "fake-dedicated-otlp-write-token"

func testWriteCredential(t *testing.T) *WriteCredential {
	t.Helper()
	credential, err := NewWriteCredential(testWriteToken)
	require.NoError(t, err)
	return credential
}

func TestOTLPDelivery_ReceivesIsolatedSignals(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://unused.example.com")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=ambient-canary,X-Ambient=ambient-canary")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "env.canary=ambient-canary")
	t.Setenv("OTEL_SERVICE_NAME", "ambient-canary")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_off")
	t.Setenv("OTEL_METRICS_EXEMPLAR_FILTER", "always_on")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", "DELTA")
	type post struct {
		user, path string
		body       []byte
	}
	posts := make(chan post, 8)
	receiver := func(user string) *httptest.Server {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, password, ok := r.BasicAuth()
			assert.True(t, ok)
			assert.Equal(t, user, got)
			assert.Equal(t, testWriteToken, password)
			assert.Empty(t, r.Header.Get("X-Ambient"))
			assert.Equal(t, "application/x-protobuf", r.Header.Get("Content-Type"))
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			posts <- post{got, r.URL.Path, body}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)
		return server
	}
	a, b := receiver("101"), receiver("202")
	var disableA atomic.Bool
	settings := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
		ns := testSettingsHeaders(t, r)
		origin := a.URL
		if ns == "stacks-202" {
			origin = b.URL
		}
		body := testSettingsBody(ns, "", origin)
		if ns == "stacks-101" && disableA.Load() {
			body = strings.Replace(body, `"enabled":true`, `"enabled":false`, 1)
		}
		_, _ = io.WriteString(w, body)
	}, nil)
	settings.AllowedOrigins = map[Signal][]string{SignalTraces: {a.URL, b.URL}, SignalMetrics: {a.URL, b.URL}}
	settings.Timeout = time.Second
	roots := x509.NewCertPool()
	roots.AddCert(a.Certificate())
	roots.AddCert(b.Certificate())
	delivery, err := NewOTLPDelivery(OTLPDeliveryOptions{
		Settings: settings, WriteCredential: testWriteCredential(t), Roots: roots, Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, delivery.Close(context.Background())) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, namespace := range []string{"stacks-101", "stacks-202"} {
		stack := testStack(t, namespace)
		wg.Go(func() {
			tl, policy, err := delivery.Traces.Acquire(ctx, stack)
			if !assert.NoError(t, err) {
				return
			}
			defer tl.Release()
			ml, _, err := delivery.Metrics.Acquire(ctx, stack)
			if !assert.NoError(t, err) {
				return
			}
			defer ml.Release()
			assert.Equal(t, CaptureMetadataOnly, policy.Capture(stack, SignalTraces, time.Now()))
			traceState, err := trace.ParseTraceState("untrusted=trace-state-canary")
			assert.NoError(t, err)
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{byte(i + 1)}, SpanID: trace.SpanID{1}, TraceState: traceState, Remote: true,
			})
			pipeline := tl.Value()
			tracer := pipeline.Tracer(CustomerTraceScope, trace.WithInstrumentationVersion("scope-canary"))
			_, span := tracer.Start(trace.ContextWithRemoteSpanContext(ctx, parent), CustomerTraceName,
				trace.WithAttributes(attribute.String(operationName, "chat"), attribute.String("prompt", testWriteToken)))
			assert.True(t, span.SpanContext().IsSampled())
			span.SetStatus(codes.Error, "status-canary")
			span.AddEvent("event-canary")
			span.End()
			_, span = tracer.Start(ctx, "name-canary")
			span.End()
			assert.NoError(t, pipeline.ForceFlush(ctx))

			meter := ml.Value().Meter(otelgenai.ScopeName, metric.WithInstrumentationVersion("scope-canary"))
			histogram, err := meter.Int64Histogram(tokenUsage, metric.WithDescription("description-canary"))
			if !assert.NoError(t, err) {
				return
			}
			histogram.Record(ctx, int64(i+1), metric.WithAttributes(attribute.String(tokenType, "input"),
				attribute.String(operationName, "label-canary"), attribute.String("model", testWriteToken)))
			unapproved, err := meter.Int64Counter("unapproved-instrument-canary")
			if !assert.NoError(t, err) {
				return
			}
			unapproved.Add(ctx, 1)
			assert.NoError(t, ml.Value().ForceFlush(ctx))
		})
	}
	wg.Wait()
	seen := map[string]bool{}
	for range 4 {
		select {
		case got := <-posts:
			key := got.user + got.path
			assert.False(t, seen[key])
			seen[key] = true
			for _, canary := range []string{testWriteToken, "canary", base64.StdEncoding.EncodeToString([]byte(got.user + ":" + testWriteToken))} {
				assert.NotContains(t, string(got.body), canary)
			}
			switch got.path {
			case otlpPath(SignalTraces):
				var body collectortrace.ExportTraceServiceRequest
				require.NoError(t, proto.Unmarshal(got.body, &body))
				require.Len(t, body.ResourceSpans, 1)
				resource := body.ResourceSpans[0]
				assert.Empty(t, resource.GetResource().GetAttributes())
				require.Len(t, resource.ScopeSpans, 1)
				require.Len(t, resource.ScopeSpans[0].Spans, 1)
				span := resource.ScopeSpans[0].Spans[0]
				assert.Equal(t, CustomerTraceName, span.Name)
				assert.Empty(t, span.TraceState)
				require.Len(t, span.Attributes, 1)
				assert.Equal(t, "chat", span.Attributes[0].Value.GetStringValue())
				expected := byte(1)
				if got.user == "202" {
					expected = 2
				}
				assert.Equal(t, expected, span.TraceId[0])
			case otlpPath(SignalMetrics):
				var body collectormetric.ExportMetricsServiceRequest
				require.NoError(t, proto.Unmarshal(got.body, &body))
				require.Len(t, body.ResourceMetrics, 1)
				resource := body.ResourceMetrics[0]
				metricWriterID(t, resource.GetResource())
				require.Len(t, resource.ScopeMetrics, 1)
				require.Len(t, resource.ScopeMetrics[0].Metrics, 1)
				m := resource.ScopeMetrics[0].Metrics[0]
				assert.Equal(t, tokenUsage, m.Name)
				require.Len(t, m.GetHistogram().GetDataPoints(), 1)
				assert.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, m.GetHistogram().GetAggregationTemporality())
				d := m.GetHistogram().GetDataPoints()[0]
				require.Len(t, d.Attributes, 1)
				assert.Equal(t, "input", d.Attributes[0].Value.GetStringValue())
				assert.Empty(t, d.Exemplars)
				expected := 1.0
				if got.user == "202" {
					expected = 2
				}
				assert.Equal(t, expected, d.GetSum())
			default:
				t.Errorf("unexpected path %q", got.path)
			}
		case <-ctx.Done():
			t.Fatalf("received %d of 4 expected OTLP requests", len(seen))
		}
	}

	stack := testStack(t, "stacks-101")
	traceLease, _, err := delivery.Traces.Acquire(ctx, stack)
	require.NoError(t, err)
	defer traceLease.Release()
	metricLease, _, err := delivery.Metrics.Acquire(ctx, stack)
	require.NoError(t, err)
	defer metricLease.Release()
	histogram, err := metricLease.Value().Meter(otelgenai.ScopeName).Int64Histogram(tokenUsage, metric.WithDescription("description-canary"))
	require.NoError(t, err)
	histogram.Record(ctx, 1)
	recordCustomerSpan(ctx, traceLease.Value())
	metricLease.Value().catalog.record(ctx, execution.CatalogOutcome{
		Catalog: "team", Decisions: []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected},
	})

	disableA.Store(true)
	cache := delivery.controller.cache
	cache.mu.Lock()
	cache.entries[stack].slots[destinationComponent].next = time.Now()
	cache.mu.Unlock()
	cache.notify()
	require.Eventually(t, func() bool {
		return !traceLease.binding.gate.valid() && !metricLease.binding.gate.valid()
	}, 2*time.Second, time.Millisecond)
	require.NoError(t, traceLease.Value().ForceFlush(ctx))
	require.NoError(t, metricLease.Value().ForceFlush(ctx))
	assert.Empty(t, posts)

}

func metricWriterID(t *testing.T, res *resourcepb.Resource) string {
	t.Helper()
	require.Len(t, res.GetAttributes(), 2)
	attrs := map[string]string{}
	for _, attr := range res.GetAttributes() {
		attrs[attr.GetKey()] = attr.GetValue().GetStringValue()
	}
	id := attrs["service.instance.id"]
	parsed, err := uuid.Parse(id)
	require.NoError(t, err)
	assert.Equal(t, uuid.Version(4), parsed.Version())
	assert.Equal(t, uuid.RFC4122, parsed.Variant())
	assert.Equal(t, map[string]string{"service.name": "grafana-ai-gateway", "service.instance.id": parsed.String()}, attrs)
	return id
}

func TestOTLPFactory_OverlappingMetricWriters(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=ambient-writer,private.attribute=canary")
	t.Setenv("OTEL_SERVICE_NAME", "ambient-service")
	posts := make(chan []byte, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if assert.NoError(t, err) {
			posts <- body
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(server.Close)
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	build := func() (MetricPipeline, func()) {
		gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
		t.Cleanup(gate.revoke)
		res, err := f.metrics(t.Context(), target, gate)
		require.NoError(t, err)
		closeProvider := sync.OnceFunc(func() { assert.NoError(t, res.Shutdown(context.Background())) })
		t.Cleanup(closeProvider)
		return res.Value, closeProvider
	}
	writerAt := func(want int64) string {
		t.Helper()
		require.Len(t, posts, 1)
		data := <-posts
		var payload collectormetric.ExportMetricsServiceRequest
		require.NoError(t, proto.Unmarshal(data, &payload))
		require.Len(t, payload.ResourceMetrics, 1)
		rm := payload.ResourceMetrics[0]
		require.Len(t, rm.ScopeMetrics, 1)
		require.Len(t, rm.ScopeMetrics[0].Metrics, 1)
		m := rm.ScopeMetrics[0].Metrics[0]
		assert.Equal(t, catalogCalls, m.Name)
		assert.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, m.GetSum().GetAggregationTemporality())
		require.Len(t, m.GetSum().GetDataPoints(), 1)
		assert.Equal(t, want, m.GetSum().GetDataPoints()[0].GetAsInt())
		return metricWriterID(t, rm.GetResource())
	}
	ctx := t.Context()
	old, closeOld := build()
	old.catalog.calls.Add(ctx, 7)
	require.NoError(t, old.ForceFlush(ctx))
	oldID := writerAt(7)

	next, closeNext := build()
	next.catalog.calls.Add(ctx, 3)
	require.NoError(t, next.ForceFlush(ctx))
	nextID := writerAt(3)
	assert.NotEqual(t, oldID, nextID)

	old.catalog.calls.Add(ctx, 4)
	closeOld()
	assert.Equal(t, oldID, writerAt(11))
	next.catalog.calls.Add(ctx, 2)
	closeNext()
	assert.Equal(t, nextID, writerAt(5))
}
