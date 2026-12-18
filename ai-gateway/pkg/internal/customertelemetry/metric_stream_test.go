package customertelemetry

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	collectormetric "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

type metricReceiver struct {
	factory otlpFactories
	target  ExportTarget
	posts   chan *metricspb.ResourceMetrics
	reject  atomic.Int32
}

func newMetricReceiver(t *testing.T) *metricReceiver {
	t.Helper()
	r := &metricReceiver{posts: make(chan *metricspb.ResourceMetrics, 32)}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		data, err := io.ReadAll(req.Body)
		var body collectormetric.ExportMetricsServiceRequest
		if !assert.NoError(t, err) || !assert.NoError(t, proto.Unmarshal(data, &body)) || !assert.Len(t, body.ResourceMetrics, 1) {
			w.WriteHeader(400)
			return
		}
		r.posts <- body.ResourceMetrics[0]
		w.Header().Set("Content-Type", "application/x-protobuf")
		switch r.reject.Swap(0) {
		case 1:
			w.WriteHeader(http.StatusBadRequest)
		case 2:
			resp, err := proto.Marshal(&collectormetric.ExportMetricsServiceResponse{PartialSuccess: &collectormetric.ExportMetricsPartialSuccess{RejectedDataPoints: 1}})
			assert.NoError(t, err)
			_, _ = w.Write(resp)
		}
	}))
	t.Cleanup(server.Close)
	r.factory = testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	r.factory.writers = &metricWriters{limit: 2}
	r.target = testExportTarget(t, r.factory, server.URL, SignalMetrics)
	return r
}

func (r *metricReceiver) open(t *testing.T) (MetricPipeline, func()) {
	t.Helper()
	gate := newExportGate(r.target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	t.Cleanup(gate.revoke)
	res, err := r.factory.metrics(t.Context(), r.target, gate)
	require.NoError(t, err)
	closeProvider := sync.OnceFunc(func() { assert.NoError(t, res.Shutdown(context.Background())) })
	t.Cleanup(closeProvider)
	return res.Value, closeProvider
}

func (r *metricReceiver) read(t *testing.T) (string, map[string]*metricspb.Metric) {
	t.Helper()
	require.NotEmpty(t, r.posts)
	p := <-r.posts
	result := map[string]*metricspb.Metric{}
	for _, sc := range p.ScopeMetrics {
		for _, m := range sc.Metrics {
			result[m.Name] = m
		}
	}
	return metricWriterID(t, p.Resource), result
}

func TestMetricExporter_IdleSeries(t *testing.T) {
	r := newMetricReceiver(t)
	p, closeProvider := r.open(t)
	ctx := t.Context()
	meter := p.Meter(CustomerTraceScope)
	duration, err := meter.Float64Histogram(operationDuration)
	require.NoError(t, err)
	tokens, err := meter.Int64Histogram(tokenUsage)
	require.NoError(t, err)
	chat := metric.WithAttributes(attribute.String(operationName, "chat"))
	other := metric.WithAttributes(attribute.String(operationName, "text_completion"))
	record := func(n int64, latency float64) {
		p.catalog.calls.Add(ctx, n)
		duration.Record(ctx, latency, chat)
		tokens.Record(ctx, n)
	}
	record(11, 0.1)
	require.NoError(t, p.ForceFlush(ctx))
	id, zero := r.read(t)
	_, active := r.read(t)
	first := active[operationDuration].GetHistogram().DataPoints[0]
	baseline := zero[operationDuration].GetHistogram().DataPoints[0]
	assert.Zero(t, baseline.Count)
	assert.Less(t, baseline.StartTimeUnixNano, baseline.TimeUnixNano)
	assert.Equal(t, baseline.StartTimeUnixNano, first.StartTimeUnixNano)
	assert.Less(t, baseline.TimeUnixNano/1e6, first.TimeUnixNano/1e6)
	assert.EqualValues(t, 11, active[catalogCalls].GetSum().DataPoints[0].GetAsInt())
	duration.Record(ctx, 1, other)
	require.NoError(t, p.ForceFlush(ctx))
	_, late := r.read(t)
	require.Len(t, late, 1)
	require.Len(t, late[operationDuration].GetHistogram().DataPoints, 1)
	assert.Zero(t, late[operationDuration].GetHistogram().DataPoints[0].Count)
	_, second := r.read(t)
	require.Len(t, second[operationDuration].GetHistogram().DataPoints, 2)
	for _, point := range second[operationDuration].GetHistogram().DataPoints {
		if point.Attributes[0].Value.GetStringValue() == "chat" {
			assert.Equal(t, first.TimeUnixNano, point.StartTimeUnixNano)
			assert.Zero(t, point.Count)
			assert.Zero(t, point.GetSum())
			assert.Equal(t, make([]uint64, len(first.BucketCounts)), point.BucketCounts)
		} else {
			assert.EqualValues(t, 1, point.Count)
		}
	}
	assert.Zero(t, second[catalogCalls].GetSum().DataPoints[0].GetAsInt())
	assert.Zero(t, second[tokenUsage].GetHistogram().DataPoints[0].Count)
	record(3, 2.5)
	require.NoError(t, p.ForceFlush(ctx))
	resumedID, resumed := r.read(t)
	assert.Equal(t, id, resumedID)
	assert.EqualValues(t, 3, resumed[catalogCalls].GetSum().DataPoints[0].GetAsInt())
	assert.Equal(t, 3.0, resumed[tokenUsage].GetHistogram().DataPoints[0].GetSum())
	for _, point := range resumed[operationDuration].GetHistogram().DataPoints {
		if point.Attributes[0].Value.GetStringValue() == "chat" {
			assert.EqualValues(t, 1, point.Count)
			assert.Equal(t, 2.5, point.GetSum())
			assert.Nil(t, point.Min)
			assert.Nil(t, point.Max)
			assert.Equal(t, []uint64{0, 0, 0, 0, 0, 1, 0, 0, 0, 0}, point.BucketCounts)
		} else {
			assert.Zero(t, point.Count)
		}
	}
	lastSample := resumed[catalogCalls].GetSum().DataPoints[0].TimeUnixNano
	require.Eventually(t, func() bool { return time.Now().UnixMilli() > int64(lastSample/1e6) }, time.Second, time.Millisecond)
	closeProvider()
	_, final := r.read(t)
	assert.Zero(t, final[catalogCalls].GetSum().DataPoints[0].GetAsInt())
	require.Len(t, r.factory.writers.idle, 1)
	require.Eventually(t, func() bool { return time.Now().UnixMilli() > r.factory.writers.idle[0].closed.UnixMilli() }, time.Second, time.Millisecond)
	next, _ := r.open(t)
	next.catalog.calls.Add(ctx, 2)
	require.NoError(t, next.ForceFlush(ctx))
	nextID, start := r.read(t)
	assert.Equal(t, id, nextID)
	assert.Zero(t, start[catalogCalls].GetSum().DataPoints[0].GetAsInt())
	_, last := r.read(t)
	assert.EqualValues(t, 2, last[catalogCalls].GetSum().DataPoints[0].GetAsInt())
}

func TestMetricExporter_UnconfirmedDelivery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason int32
	}{{"rejected", 1}, {"partial", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMetricReceiver(t)
			p, closeProvider := r.open(t)
			ctx := t.Context()
			read := func(want int64) uint64 {
				t.Helper()
				_, ms := r.read(t)
				d := ms[catalogCalls].GetSum().DataPoints[0]
				assert.Equal(t, want, d.GetAsInt())
				return d.TimeUnixNano
			}
			fail := func() {
				t.Helper()
				r.reject.Store(tc.reason)
				require.ErrorIs(t, p.ForceFlush(ctx), errOTLPExport)
			}
			p.catalog.calls.Add(ctx, 11)
			fail()
			ts := read(0)
			assert.Empty(t, r.posts)
			require.NoError(t, p.ForceFlush(ctx))
			assert.Equal(t, ts, read(0))
			read(11)
			p.catalog.calls.Add(ctx, 5)
			fail()
			read(16)
			require.NoError(t, p.ForceFlush(ctx))
			read(16)
			fail()
			reset := read(0)
			p.catalog.calls.Add(ctx, 2)
			require.NoError(t, p.ForceFlush(ctx))
			assert.Equal(t, reset, read(0))
			read(2)
			closeProvider()
			read(0)
			assert.Empty(t, r.factory.writers.idle)
		})
	}
}

func TestMetricWriters_ExclusiveBoundedReuse(t *testing.T) {
	w := &metricWriters{limit: 1}
	now := time.Now()
	a := ExportTarget{Stack: testStack(t, "stacks-101"), Signal: SignalMetrics}
	b := ExportTarget{Stack: testStack(t, "stacks-202"), Signal: SignalMetrics}
	id := uuid.New()
	w.release(a, id, now)
	var matches atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			got, err := w.take(a, now.Add(time.Second))
			assert.NoError(t, err)
			if got == id {
				matches.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, matches.Load())
	changed := a
	changed.Destination.Endpoint = "https://changed.example"
	rotated := a
	rotated.Destination.Credential.Version = "next"
	for _, tc := range []struct {
		name   string
		target ExportTarget
		delay  time.Duration
	}{
		{"destination", changed, time.Second},
		{"credential rotation", rotated, time.Second},
		{"stack", b, time.Second},
		{"same millisecond", a, 0},
		{"expired", a, metricWriterRetention},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.release(a, id, now)
			got, err := w.take(tc.target, now.Add(tc.delay))
			require.NoError(t, err)
			assert.NotEqual(t, id, got)
		})
	}
	w.release(a, id, now)
	w.release(b, uuid.New(), now)
	require.Len(t, w.idle, 1)
	assert.Equal(t, b, w.idle[0].target)
}

func TestMetricExporter_RevokedBeforeIdleReset(t *testing.T) {
	r := newMetricReceiver(t)
	gate := newExportGate(r.target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	t.Cleanup(gate.revoke)
	res, err := r.factory.metrics(t.Context(), r.target, gate)
	require.NoError(t, err)
	res.Value.catalog.calls.Add(t.Context(), 11)
	require.NoError(t, res.Value.ForceFlush(t.Context()))
	require.Len(t, r.posts, 2)
	gate.revoke()
	require.NoError(t, res.Shutdown(t.Context()))
	assert.Len(t, r.posts, 2)
	assert.Empty(t, r.factory.writers.idle)
}
