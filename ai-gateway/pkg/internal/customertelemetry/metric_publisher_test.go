package customertelemetry

import (
	"context"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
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
