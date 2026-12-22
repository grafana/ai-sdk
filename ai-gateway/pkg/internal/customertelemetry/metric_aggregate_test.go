package customertelemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

type aggregateClock struct {
	metricstore.Store
	now                   time.Time
	failBefore, failAfter bool
}

func (c *aggregateClock) Update(ctx context.Context, key [32]byte, fn func([]byte, time.Time) ([]byte, error)) error {
	if c.failBefore {
		c.failBefore = false
		return context.DeadlineExceeded
	}
	err := c.Store.Update(ctx, key, func(b []byte, _ time.Time) ([]byte, error) { return fn(b, c.now) })
	if err == nil && c.failAfter {
		c.failAfter = false
		return errors.Join(metricstore.ErrCommitUnknown, context.DeadlineExceeded)
	}
	return err
}

type aggregateSink struct {
	sdkmetric.Exporter
	mu     sync.Mutex
	values []int64
	starts []int64
	failAt int
}

func (s *aggregateSink) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			for _, p := range m.Data.(metricdata.Sum[int64]).DataPoints {
				s.values = append(s.values, p.Value)
				s.starts = append(s.starts, p.StartTime.UnixMilli())
			}
		}
	}
	if s.failAt == len(s.values) {
		return errors.New("unavailable")
	}
	return nil
}

func aggregateFixture(t *testing.T) (*aggregateClock, *aggregateSink, func(string) *aggregateExporter) {
	t.Helper()
	clock := &aggregateClock{Store: metricstore.NewMemory(8), now: time.Now()}
	sink := new(aggregateSink)
	return clock, sink, func(stack string) *aggregateExporter {
		target := ExportTarget{Stack: testStack(t, "stacks-"+stack), Signal: SignalMetrics, Destination: Destination{Endpoint: "https://collector.example/otlp/v1/metrics", IngestionIdentity: stack}}
		gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
		t.Cleanup(gate.revoke)
		return newAggregateExporter(clock, target, gate)
	}
}

func cumulativeCalls(n int64) *metricdata.ResourceMetrics {
	d := metricdata.Sum[int64]{IsMonotonic: true, Temporality: metricdata.CumulativeTemporality, DataPoints: []metricdata.DataPoint[int64]{{Value: n, Attributes: attribute.NewSet(attribute.String(catalogName, "demo"))}}}
	return &metricdata.ResourceMetrics{Resource: resource.NewSchemaless(attribute.String("host.name", "private-host")), ScopeMetrics: []metricdata.ScopeMetrics{{Metrics: []metricdata.Metrics{{Name: catalogCalls, Data: d}}}}}
}

func publishAggregate(ctx context.Context, p *aggregateExporter, sink *aggregateSink) error {
	pub := metricPublication{store: p.store, key: p.key}
	snapshot, err := pub.reserve(ctx)
	if err != nil || snapshot == nil {
		return err
	}
	return pub.publish(ctx, p.gate, sink, snapshot)
}

func TestMetricAggregation(t *testing.T) {
	ctx := t.Context()
	t.Run("concurrent writers and replacement", func(t *testing.T) {
		clock, sink, build := aggregateFixture(t)
		var wg sync.WaitGroup
		for i := 1; i <= 16; i++ {
			p := build("101")
			wg.Go(func() { assert.NoError(t, p.Export(ctx, cumulativeCalls(int64(i)))) })
		}
		wg.Wait()
		require.Empty(t, sink.values)
		for range 16 {
			wg.Go(func() { assert.NoError(t, publishAggregate(ctx, build("101"), sink)) })
		}
		wg.Wait()
		require.Equal(t, []int64{0, 136}, sink.values)
		clock.now = clock.now.Add(metricInterval)
		replacement := build("101")
		require.NoError(t, replacement.Export(ctx, cumulativeCalls(4)))
		require.NoError(t, publishAggregate(ctx, replacement, sink))
		require.EqualValues(t, 140, sink.values[2])
		clock.now = clock.now.Add(metricInterval)
		require.NoError(t, replacement.Export(ctx, cumulativeCalls(7)))
		require.NoError(t, publishAggregate(ctx, replacement, sink))
		require.EqualValues(t, 143, sink.values[3])
		require.NoError(t, build("102").Export(ctx, cumulativeCalls(8)))
		require.NoError(t, publishAggregate(ctx, build("102"), sink))
		assert.Equal(t, []int64{0, 8}, sink.values[4:])
	})
	for _, after := range []bool{true, false} {
		t.Run(fmt.Sprintf("commit response lost=%t", after), func(t *testing.T) {
			clock, sink, build := aggregateFixture(t)
			p := build("101")
			clock.failAfter = after
			clock.failBefore = !after
			require.ErrorIs(t, p.Export(ctx, cumulativeCalls(11)), context.DeadlineExceeded)
			assert.Empty(t, sink.values)
			clock.now = clock.now.Add(metricInterval)
			require.NoError(t, p.Export(ctx, cumulativeCalls(16)))
			require.NoError(t, publishAggregate(ctx, p, sink))
			assert.Equal(t, []int64{0, 16}, sink.values)
			clock.now = clock.now.Add(metricInterval)
			require.NoError(t, p.Export(ctx, cumulativeCalls(16)))
			require.NoError(t, publishAggregate(ctx, p, sink))
			assert.Equal(t, []int64{0, 16, 16}, sink.values)
		})
	}
	t.Run("failed zero never precedes an unguarded positive", func(t *testing.T) {
		clock, sink, build := aggregateFixture(t)
		sink.failAt = 1
		p := build("101")
		require.NoError(t, p.Export(ctx, cumulativeCalls(11)))
		require.Error(t, publishAggregate(ctx, p, sink))
		require.Equal(t, []int64{0}, sink.values)
		clock.now = clock.now.Add(6 * time.Hour)
		require.NoError(t, build("101").Export(ctx, cumulativeCalls(5)))
		require.NoError(t, publishAggregate(ctx, build("101"), sink))
		require.Equal(t, []int64{0, 0, 16}, sink.values)
		latest := clock.now.UnixMilli() - 1
		require.Less(t, sink.starts[0], latest)
		clock.now = clock.now.Add(metricInterval)
		require.NoError(t, publishAggregate(ctx, build("101"), sink))
		require.Equal(t, []int64{latest, latest, latest}, sink.starts[1:])
	})
	t.Run("failed positive remains committed", func(t *testing.T) {
		clock, sink, build := aggregateFixture(t)
		sink.failAt = 2
		p := build("101")
		require.NoError(t, p.Export(ctx, cumulativeCalls(11)))
		require.Error(t, publishAggregate(ctx, p, sink))
		clock.now = clock.now.Add(seriesRetention + time.Minute)
		require.NoError(t, p.Export(ctx, cumulativeCalls(11)))
		require.NoError(t, publishAggregate(ctx, p, sink))
		require.Equal(t, []int64{0, 11, 11}, sink.values)
		clock.now = clock.now.Add(metricInterval)
		require.NoError(t, p.Export(ctx, cumulativeCalls(16)))
		require.NoError(t, publishAggregate(ctx, p, sink))
		require.Equal(t, []int64{0, 11, 11, 16}, sink.values)
	})
	t.Run("revocation expiry and idle GC", func(t *testing.T) {
		clock, sink, build := aggregateFixture(t)
		p := build("101")
		p.gate.revoke()
		require.ErrorIs(t, p.Export(ctx, cumulativeCalls(11)), ErrExportDenied)
		p = build("101")
		p.gate.limit(time.Now().Add(-time.Minute))
		require.ErrorIs(t, p.Export(ctx, cumulativeCalls(11)), ErrExportDenied)
		p = build("101")
		require.NoError(t, p.Export(ctx, cumulativeCalls(5)))
		require.NoError(t, publishAggregate(ctx, p, sink))
		clock.now = clock.now.Add(seriesRetention + time.Minute)
		require.NoError(t, publishAggregate(ctx, p, sink))
		require.NoError(t, p.Export(ctx, cumulativeCalls(5)))
		keys, err := clock.List(ctx, nil, 1)
		require.NoError(t, err)
		require.Empty(t, keys)
		require.NoError(t, p.Export(ctx, cumulativeCalls(8)))
		keys, err = clock.List(ctx, nil, 1)
		require.NoError(t, err)
		require.Equal(t, [][32]byte{p.key}, keys)
		require.NoError(t, publishAggregate(ctx, p, sink))
		require.Equal(t, []int64{0, 5, 0, 3}, sink.values)
	})
}

func TestMetricSnapshot(t *testing.T) {
	t.Run("overflow preserves totals across providers", func(t *testing.T) {
		a, err := loadAggregate(nil)
		require.NoError(t, err)
		for i := range 100 {
			attrs := attribute.NewSet(attribute.String(catalogName, fmt.Sprintf("catalog-%d", i)), attribute.Int(candidatePosition, 1))
			if i == 99 {
				attrs = attribute.NewSet(attribute.Bool("otel.metric.overflow", true))
			}
			k, err := seriesKey(catalogCalls, attrs)
			require.NoError(t, err)
			require.NoError(t, a.apply(10, nil, metricSnapshot{k: {Integer: 1}}))
		}
		require.Len(t, a.Series, customerMetricCardinality)
		rm, err := renderMetrics(a.Series, 10, false)
		require.NoError(t, err)
		got, err := captureMetrics(rm)
		require.NoError(t, err)
		var total int64
		for _, v := range got {
			total += v.Integer
		}
		assert.EqualValues(t, 100, total)
	})
	t.Run("reject unsupported or mismatched series", func(t *testing.T) {
		_, err := seriesKey(catalogCalls, attribute.NewSet(attribute.String("user.id", "private")))
		require.ErrorIs(t, err, errMetricState)
		invalid := cumulativeCalls(2)
		invalid.ScopeMetrics[0].Metrics[0].Name = "unrelated"
		_, err = captureMetrics(invalid)
		require.ErrorIs(t, err, errMetricState)
		_, err = loadAggregate([]byte("{}"))
		require.ErrorIs(t, err, errMetricState)
		_, err = measurement{Buckets: []uint64{2}}.increment(measurement{Buckets: []uint64{3}})
		require.ErrorIs(t, err, errMetricState)
		require.ErrorIs(t, (&measurement{Integer: math.MaxInt64}).add(measurement{Integer: 1}), errMetricState)
	})
	t.Run("histogram snapshot owns its buckets and preserves zeros", func(t *testing.T) {
		_, bounds := metricDefinition(tokenUsage)
		buckets := make([]uint64, len(bounds)+1)
		buckets[0] = 2
		point := metricdata.HistogramDataPoint[int64]{Bounds: bounds, BucketCounts: buckets, Count: 2, Sum: 0, Attributes: attribute.NewSet(attribute.String(tokenType, "input"))}
		rm := cumulativeCalls(1)
		rm.ScopeMetrics[0].Metrics[0] = metricdata.Metrics{Name: tokenUsage, Data: metricdata.Histogram[int64]{Temporality: metricdata.CumulativeTemporality, DataPoints: []metricdata.HistogramDataPoint[int64]{point}}}
		snapshot, err := captureMetrics(rm)
		require.NoError(t, err)
		buckets[0] = 3
		_, err = captureMetrics(rm)
		require.ErrorIs(t, err, errMetricState)
		a, err := loadAggregate(nil)
		require.NoError(t, err)
		require.NoError(t, a.apply(10, nil, snapshot))
		data, err := json.Marshal(a)
		require.NoError(t, err)
		assert.False(t, strings.Contains(string(data), "private-host"))
		for _, p := range a.Series {
			assert.EqualValues(t, 2, p.Total.Buckets[0])
		}
		require.Len(t, a.Series, 1)
	})
}

func TestMetricAggregation_AmbientBatchSize(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_MAX_BATCH_SIZE", "1")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	f.metricStore = metricstore.NewMemory(1)
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	defer gate.revoke()
	resource, err := f.metrics(t.Context(), target, gate)
	require.NoError(t, err)
	defer func() { assert.NoError(t, resource.Shutdown(t.Context())) }()
	resource.Value.catalog.calls.Add(t.Context(), 3)
	resource.Value.catalog.attempts.Add(t.Context(), 4)
	for range 2 {
		require.NoError(t, resource.Value.ForceFlush(t.Context()))
	}
	key := metricDestinationKey(target)
	require.NoError(t, f.metricStore.Update(t.Context(), key, func(raw []byte, _ time.Time) ([]byte, error) {
		state, err := loadAggregate(raw)
		if err != nil {
			return nil, err
		}
		assert.Len(t, state.Series, 2)
		for k, v := range state.Series {
			assert.False(t, v.Ready)
			if strings.Contains(k, catalogCalls) {
				assert.EqualValues(t, 3, v.Total.Integer)
			} else {
				assert.EqualValues(t, 4, v.Total.Integer)
			}
		}
		return nil, nil
	}))
}

func TestMetricAggregation_DatabaseUnavailableBeforeUpdate(t *testing.T) {
	clock, sink, build := aggregateFixture(t)
	p := build("101")
	clock.failBefore = true
	require.ErrorIs(t, p.Export(t.Context(), cumulativeCalls(11)), context.DeadlineExceeded)
	p.pendingAt = time.Now().Add(-producerRetention)
	clock.now = clock.now.Add(producerRetention)
	require.NoError(t, p.Export(t.Context(), cumulativeCalls(16)))
	require.NoError(t, publishAggregate(t.Context(), p, sink))
	assert.Equal(t, []int64{0, 16}, sink.values)
}

func TestMetricAggregation_ProfileMismatch(t *testing.T) {
	a, err := loadAggregate(nil)
	require.NoError(t, err)
	a.Profile = metricProfile(func(name string) (sdkmetric.Stream, []float64) {
		d, bounds := metricDefinition(name)
		if name == operationDuration {
			bounds[0] = 0.01
		}
		return d, bounds
	})
	encoded, err := json.Marshal(a)
	require.NoError(t, err)
	_, err = loadAggregate(encoded)
	require.ErrorIs(t, err, errMetricState)
}

func TestMetricAggregation_ConcurrentIncrementDuringDelivery(t *testing.T) {
	clock, sink, build := aggregateFixture(t)
	first, second := build("101"), build("101")
	require.NoError(t, first.Export(t.Context(), cumulativeCalls(11)))
	pub := metricPublication{store: first.store, key: first.key}
	snapshot, err := pub.reserve(t.Context())
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.NoError(t, second.Export(t.Context(), cumulativeCalls(5)))
	require.NoError(t, pub.publish(t.Context(), first.gate, sink, snapshot))
	clock.now = clock.now.Add(seriesRetention + time.Minute)
	require.NoError(t, publishAggregate(t.Context(), build("101"), sink))
	require.Equal(t, []int64{0, 11, 16}, sink.values)
}

func TestMetricAggregate_OverflowSurvivesVacancy(t *testing.T) {
	a, err := loadAggregate(nil)
	require.NoError(t, err)
	label := func(n int) string {
		k, err := seriesKey(catalogCalls, attribute.NewSet(attribute.String(catalogName, fmt.Sprintf("catalog-%d", n))))
		require.NoError(t, err)
		return k
	}
	for i := range customerMetricCardinality - 1 {
		k := label(i)
		require.NoError(t, a.apply(1, nil, metricSnapshot{k: {Integer: 1}}))
		a.Series[k].Delivered = a.Series[k].Revision
	}
	key := label(99)
	require.NoError(t, a.apply(100, nil, metricSnapshot{key: {Integer: 5}}))
	data, err := json.Marshal(a)
	require.NoError(t, err)
	a, err = loadAggregate(data)
	require.NoError(t, err)
	now := 1 + seriesRetention.Milliseconds()
	require.NoError(t, a.expire(now))
	require.Len(t, a.Series, 1)
	require.NoError(t, a.apply(now, nil, metricSnapshot{key: {Integer: 3}}))
	require.NotContains(t, a.Series, key)
	overflow, err := seriesKey(catalogCalls, attribute.NewSet(attribute.Bool("otel.metric.overflow", true)))
	require.NoError(t, err)
	require.EqualValues(t, 8, a.Series[overflow].Total.Integer)
	require.NoError(t, a.apply(now, nil, metricSnapshot{label(100): {Integer: 1}}))
	require.Contains(t, a.Series, label(100))
	for i := range maxFolded + customerMetricCardinality + 3 {
		require.NoError(t, a.apply(now, nil, metricSnapshot{label(200 + i): {Integer: 1}}))
	}
	require.Len(t, a.Series[overflow].Folded, maxFolded)
	delete(a.Series, label(100))
	require.NoError(t, a.apply(now, nil, metricSnapshot{label(1000): {Integer: 1}}))
	require.NotContains(t, a.Series, label(1000))
	a.Series[overflow].Delivered = a.Series[overflow].Revision
	now += seriesRetention.Milliseconds()
	require.NoError(t, a.expire(now))
	require.NoError(t, a.apply(now, nil, metricSnapshot{key: {Integer: 2}}))
	require.EqualValues(t, 2, a.Series[key].Total.Integer)
}
