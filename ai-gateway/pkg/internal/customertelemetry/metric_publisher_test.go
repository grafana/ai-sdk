package customertelemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	collectormetric "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

func seededPublisher(t *testing.T, handler http.HandlerFunc) (*metricPublisher, *aggregateClock, ExportTarget) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	clock := &aggregateClock{Store: metricstore.NewMemory(8), now: time.Now()}
	f.metricStore = clock
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	g := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	defer g.revoke()
	producer := newAggregateExporter(clock, target, g)
	require.NoError(t, producer.Export(t.Context(), cumulativeCalls(7)))
	cache, err := newDiscoveryCache(cacheTestOptions())
	require.NoError(t, err)
	t.Cleanup(cache.stop)
	cache.snapshots = metricResolver(target, PreferenceAbsent)
	return &metricPublisher{factories: f, controller: &Controller{cache: cache}}, clock, target
}

func metricResolver(target ExportTarget, pref PreferenceState) SnapshotResolver {
	return snapshotResolverFunc(func(_ context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
		input := destinationInput(stack.Namespace())
		input.Signals = map[Signal]Destination{SignalMetrics: target.Destination}
		input.ValidUntil = now.Add(time.Minute)
		d, err := NewDestinations(stack, input, now)
		if err != nil {
			return Destinations{}, Policy{}, err
		}
		p, err := cachePolicy(stack, now, time.Minute, pref)
		return d, p, err
	})
}

func TestMetricPublisher_Authorization(t *testing.T) {
	var writes atomic.Int64
	publisher, clock, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	cache := publisher.controller.cache
	cache.snapshots = metricResolver(target, PreferenceDisabled)
	publisher.scan(t.Context())
	require.Zero(t, writes.Load())
	clock.now = clock.now.Add(metricInterval)
	rotated := target
	rotated.Destination.Endpoint = "https://replacement.example/otlp/v1/metrics"
	publisher.factories.allowed[SignalMetrics]["https://replacement.example"] = true
	cache.snapshots = metricResolver(rotated, PreferenceAbsent)
	require.NoError(t, publisher.send(t.Context(), metricDestinationKey(target)))
	require.Zero(t, writes.Load())
	clock.now = clock.now.Add(metricInterval)
	cache.snapshots = metricResolver(target, PreferenceAbsent)
	publisher.scan(t.Context())
	require.EqualValues(t, 2, writes.Load())
	require.Empty(t, cache.entries, "publication must not consume inference cache slots")
	require.Empty(t, publisher.controller.metricReads)
	clock.now = clock.now.Add(seriesRetention)
	publisher.scan(t.Context())
	require.EqualValues(t, 2, writes.Load(), "idle publication must not extend series lifetime")
}

func TestMetricPublisher_Backoff(t *testing.T) {
	var writes atomic.Int64
	publisher, clock, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		w.WriteHeader(http.StatusForbidden)
	})
	key := metricDestinationKey(target)
	require.NoError(t, publisher.send(t.Context(), key))
	require.EqualValues(t, 1, writes.Load())
	clock.now = clock.now.Add(metricInterval)
	standby := &metricPublisher{controller: publisher.controller, factories: publisher.factories}
	require.NoError(t, standby.send(t.Context(), key))
	require.EqualValues(t, 1, writes.Load())
	clock.now = clock.now.Add(metricInterval)
	require.NoError(t, standby.send(t.Context(), key))
	require.EqualValues(t, 2, writes.Load())
}

func TestMetricPublisher_Revocation(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	publisher, _, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(canceled)
	})
	c := publisher.controller
	done := make(chan error, 1)
	go func() { done <- publisher.send(t.Context(), metricDestinationKey(target)) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no HTTP request")
	}
	c.cache.mu.Lock()
	c.publish(target.Stack, CacheResult{})
	c.cache.mu.Unlock()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("in-flight HTTP request survived revocation")
	}
	assert.ErrorIs(t, <-done, context.Canceled)
	require.Empty(t, c.metricReads)
}

func TestMetricPublisher_SeparateExportBudgets(t *testing.T) {
	var writes atomic.Int64
	p, _, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		// Each request fits individually, but together they exceed one timeout.
		select {
		case <-time.After(otlpExportTimeout * 3 / 5):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	})
	require.NoError(t, p.send(t.Context(), metricDestinationKey(target)))
	require.EqualValues(t, 2, writes.Load())
}

func TestMetricPublisher_ResidentAuthority(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		keep bool
	}{
		{"disabled", nil, false},
		{"absent", ErrResolutionAbsent, false},
		{"denied", ErrResolutionDenied, false},
		{"invalid", ErrSnapshot, false},
		{"transient", errors.New("unavailable"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int64
			p, _, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) { writes.Add(1) })
			cache := p.controller.cache
			cache.publisher = p.controller
			allow := cache.snapshots
			deny := metricResolver(target, PreferenceDisabled)
			var calls atomic.Int64
			cache.snapshots = snapshotResolverFunc(func(ctx context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
				if calls.Add(1) == 1 {
					return allow.ResolveSnapshots(ctx, stack, now)
				}
				if tc.err != nil {
					return Destinations{}, Policy{}, tc.err
				}
				return deny.ResolveSnapshots(ctx, stack, now)
			})
			first := cache.Lookup(t.Context(), target.Stack)
			guard := &metricRead{stack: target.Stack, key: metricDestinationKey(target)}
			require.True(t, guard.matches(first, time.Now()))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			guard.cancel = cancel
			require.True(t, p.controller.watchMetricRead(guard))
			defer p.controller.unwatchMetricRead(guard)
			p.scan(t.Context())
			require.Zero(t, writes.Load())
			require.EqualValues(t, 2, calls.Load())
			require.Equal(t, tc.keep, ctx.Err() == nil)
			require.Equal(t, tc.keep, guard.matches(cache.Lookup(t.Context(), target.Stack), time.Now()))
		})
	}
}

func TestMetricPublisher_Resource(t *testing.T) {
	payloads := make(chan []byte, 2)
	p, _, target := seededPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		payloads <- b
	})
	require.NoError(t, p.send(t.Context(), metricDestinationKey(target)))
	require.Len(t, payloads, 2)
	for _, want := range []int64{0, 7} {
		var body collectormetric.ExportMetricsServiceRequest
		require.NoError(t, proto.Unmarshal(<-payloads, &body))
		require.Len(t, body.ResourceMetrics, 1)
		rm := body.ResourceMetrics[0]
		attrs := rm.GetResource().GetAttributes()
		require.Len(t, attrs, 1)
		require.Equal(t, "service.name", attrs[0].Key)
		require.Equal(t, "grafana-ai-gateway", attrs[0].Value.GetStringValue())
		require.Equal(t, want, rm.ScopeMetrics[0].Metrics[0].GetSum().DataPoints[0].GetAsInt())
	}
}
