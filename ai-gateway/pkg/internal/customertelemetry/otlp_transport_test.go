package customertelemetry

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

func testOTLPFactories(t *testing.T, server *httptest.Server, logger *slog.Logger) otlpFactories {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return otlpFactories{
		credential: testWriteCredential(t), roots: roots, logger: logger, now: time.Now,
		allowed: map[Signal]map[string]bool{SignalTraces: {server.URL: true}, SignalMetrics: {server.URL: true}},
	}
}

func testExportTarget(t *testing.T, f otlpFactories, origin string, signal Signal) ExportTarget {
	t.Helper()
	return ExportTarget{Stack: testStack(t, "stacks-101"), Signal: signal, Destination: Destination{
		Endpoint: origin + otlpPath(signal), IngestionIdentity: "101", Credential: f.credential.reference(signal),
	}}
}

func recordCustomerSpan(ctx context.Context, pipeline TracePipeline) {
	_, span := pipeline.Tracer(CustomerTraceScope).Start(ctx, CustomerTraceName)
	span.End()
}

func TestOTLPFactory_RejectsUnboundConfiguration(t *testing.T) {
	const origin = "https://collector.example"
	f := otlpFactories{credential: testWriteCredential(t), allowed: map[Signal]map[string]bool{SignalTraces: {origin: true}}}
	for _, tc := range []struct {
		name   string
		change func(*ExportTarget)
	}{
		{name: "different origin", change: func(t *ExportTarget) { t.Destination.Endpoint = "https://other.example" + otlpPath(SignalTraces) }},
		{name: "different path", change: func(t *ExportTarget) { t.Destination.Endpoint = origin + otlpPath(SignalMetrics) }},
		{name: "identity mismatch", change: func(t *ExportTarget) { t.Destination.IngestionIdentity = "202" }},
		{name: "old version", change: func(t *ExportTarget) { t.Destination.Credential.Version = "obsolete" }},
		{name: "other signal credential", change: func(t *ExportTarget) { t.Destination.Credential = f.credential.reference(SignalMetrics) }},
		{name: "plaintext", change: func(t *ExportTarget) { t.Destination.Endpoint = "http://collector.example" + otlpPath(SignalTraces) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := testExportTarget(t, f, origin, SignalTraces)
			tc.change(&target)
			gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), time.Second)
			t.Cleanup(gate.revoke)
			_, err := f.traces(t.Context(), target, gate)
			assert.ErrorIs(t, err, ErrExportTarget)
		})
	}
	target := testExportTarget(t, f, origin, SignalTraces)
	gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), time.Second)
	t.Cleanup(gate.revoke)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	res, err := f.traces(ctx, target, gate)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, res.Shutdown)
}

func TestOTLPFactory_TransportFailureAndRejection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		trust  bool
		want   error
		hits   int32
	}{
		{name: "untrusted certificate", status: 200, want: errOTLPExport},
		{name: "redirect", status: 307, trust: true, want: errOTLPExport, hits: 2},
		{name: "unauthorized", status: 401, trust: true, hits: 1},
		{name: "forbidden", status: 403, trust: true, hits: 1},
		{name: "transport interrupted", trust: true, want: errOTLPExport, hits: 2},
		{name: "collector error body", status: 400, trust: true, want: errOTLPExport, hits: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var primary, redirected atomic.Int32
			sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
			}))
			defer sink.Close()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				primary.Add(1)
				user, password, ok := r.BasicAuth()
				assert.True(t, ok)
				assert.Equal(t, "101", user)
				assert.Equal(t, testWriteToken, password)
				if tc.status == 0 {
					connection, _, err := http.NewResponseController(w).Hijack()
					if assert.NoError(t, err) {
						_ = connection.Close()
					}
					return
				}
				w.Header().Set("Location", sink.URL+otlpPath(SignalMetrics))
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, "collector-private-body "+password)
			}))
			defer server.Close()
			var logs bytes.Buffer
			f := testOTLPFactories(t, server, slog.New(slog.NewJSONHandler(&logs, nil)))
			if !tc.trust {
				f.roots = x509.NewCertPool()
			}
			target := testExportTarget(t, f, server.URL, SignalMetrics)
			gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), time.Second)
			res, err := f.metrics(t.Context(), target, gate)
			require.NoError(t, err)
			t.Cleanup(func() {
				gate.revoke()
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				assert.NoError(t, res.Shutdown(ctx))
			})
			histogram, err := res.Value.Meter(CustomerTraceScope).Int64Histogram(tokenUsage)
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			for range 2 {
				histogram.Record(ctx, 1)
				err = res.Value.ForceFlush(ctx)
				if tc.want == nil {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, tc.want)
					assert.NotContains(t, err.Error(), testWriteToken)
					assert.NotContains(t, err.Error(), server.URL)
				}
			}
			assert.Zero(t, redirected.Load())
			assert.Equal(t, tc.hits, primary.Load())
			if tc.status == 401 || tc.status == 403 {
				assert.Contains(t, logs.String(), "customer telemetry write rejected")
				assert.Contains(t, logs.String(), `"stack_id":"101"`)
			}
			assert.NotContains(t, logs.String(), testWriteToken)
			assert.NotContains(t, logs.String(), "collector-private-body")
			assert.NotContains(t, logs.String(), server.URL)
		})
	}
}

func TestOTLPFactory_GatesQueuedSendsAndRetries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queued bool
		revoke func(*ExportGate)
	}{
		{name: "queued revocation", queued: true, revoke: (*ExportGate).revoke},
		{name: "queued expiry", queued: true, revoke: func(g *ExportGate) { g.limit(time.Now()) }},
		{name: "transient error retries with valid authority"},
		{name: "revoked before retry", revoke: (*ExportGate).revoke},
		{name: "expired before retry", revoke: func(g *ExportGate) { g.limit(time.Now()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			first, proceed := make(chan struct{}), make(chan struct{})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					close(first)
					select {
					case <-proceed:
					case <-r.Context().Done():
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			target := testExportTarget(t, f, server.URL, SignalTraces)
			gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), time.Second)
			res, err := f.traces(ctx, target, gate)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, res.Shutdown(context.Background())) })
			recordCustomerSpan(ctx, res.Value)
			if tc.queued {
				tc.revoke(gate)
				require.NoError(t, res.Value.ForceFlush(ctx))
				assert.Zero(t, hits.Load())
				return
			}
			done := make(chan error, 1)
			go func() { done <- res.Value.ForceFlush(ctx) }()
			select {
			case <-first:
			case <-ctx.Done():
				t.Fatal("expected initial export attempt")
			}
			want := int32(2)
			if tc.revoke != nil {
				want = 1
				tc.revoke(gate)
			}
			close(proceed)
			select {
			case err := <-done:
				if tc.revoke == nil {
					assert.NoError(t, err)
				} else if err != nil {
					assert.True(t, errors.Is(err, context.Canceled) || errors.Is(err, errOTLPExport), "unexpected error: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("export exceeded context")
			}
			assert.Equal(t, want, hits.Load())
		})
	}
}

func TestOTLPFactory_ConcurrentMetricFlushAndShutdown(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Header.Get("Authorization") == "" {
			t.Error("missing synthetic ingest authentication")
		}
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	logger := slog.New(slog.DiscardHandler)
	f := testOTLPFactories(t, server, logger)
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	t.Cleanup(gate.revoke)
	res, err := f.metrics(t.Context(), target, gate)
	require.NoError(t, err)
	otherProvider := sdkmetric.NewMeterProvider()
	defer func() { assert.NoError(t, otherProvider.Shutdown(context.Background())) }()

	metric, err := res.Value.Meter(CustomerTraceScope).Int64Histogram(tokenUsage)
	require.NoError(t, err)
	metric.Record(t.Context(), 1)
	first := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	go func() { first <- res.Value.ForceFlush(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no pending export")
	}

	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	require.ErrorIs(t, res.Value.ForceFlush(short), context.DeadlineExceeded)

	gate.revoke()
	shutdown, stopShutdown := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stopShutdown()
	require.NoError(t, res.Shutdown(shutdown))
	require.NoError(t, otherProvider.ForceFlush(ctx))
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("gate cancellation did not reach pending HTTP request")
	}
	select {
	case err := <-first:
		if err != nil {
			assert.ErrorIs(t, err, context.Canceled)
		}
	case <-ctx.Done():
		t.Fatal("first flush did not return")
	}
	require.ErrorIs(t, res.Value.ForceFlush(ctx), sdkmetric.ErrReaderShutdown)
}

func TestOTLPFactory_PoolCleansPartialMetricBuild(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	built := make(chan MetricPipeline, 1)
	pool, err := NewPool(func(ctx context.Context, target ExportTarget, gate *ExportGate) (Resource[MetricPipeline], error) {
		res, err := f.metrics(ctx, target, gate)
		if err != nil {
			return res, err
		}
		built <- res.Value
		return res, ErrBuild
	}, poolTestOptions())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, pool.Close(context.Background())) })
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	destinations, policy := otlpMetricSnapshots(t, target)
	binding, err := pool.Update(target.Stack, SignalMetrics, destinations, policy)
	require.NoError(t, err)
	_, err = binding.Acquire(t.Context())
	require.ErrorIs(t, err, ErrBuild)
	pipeline := <-built
	require.Eventually(t, func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		return errors.Is(pipeline.ForceFlush(ctx), sdkmetric.ErrReaderShutdown)
	}, time.Second, time.Millisecond)
}

func otlpMetricSnapshots(t *testing.T, target ExportTarget) (Destinations, Policy) {
	t.Helper()
	now := time.Now()
	destinations, err := NewDestinations(target.Stack, DestinationInput{
		Namespace: target.Stack.Namespace(), Revision: "test", ValidUntil: now.Add(time.Minute),
		Signals: map[Signal]Destination{SignalMetrics: target.Destination},
	}, now)
	require.NoError(t, err)
	policy, err := cachePolicy(target.Stack, now, time.Minute, PreferenceAbsent)
	require.NoError(t, err)
	return destinations, policy
}

func TestOTLPFactory_MetricPoolReusesCapacityAfterFailedFinalExport(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	opts := poolTestOptions()
	opts.MaxResources = 1
	opts.IdleRetention = 50 * time.Millisecond
	opts.MaintenanceInterval = 10 * time.Millisecond
	pool, err := NewPool(f.metrics, opts)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, pool.Close(context.Background())) })

	target := testExportTarget(t, f, server.URL, SignalMetrics)
	d, p := otlpMetricSnapshots(t, target)
	binding, err := pool.Update(target.Stack, SignalMetrics, d, p)
	require.NoError(t, err)
	lease, err := binding.Acquire(t.Context())
	require.NoError(t, err)
	histogram, err := lease.Value().Meter(CustomerTraceScope).Int64Histogram(tokenUsage)
	require.NoError(t, err)
	histogram.Record(t.Context(), 1)
	lease.Release()
	require.Eventually(t, func() bool { return hits.Load() > 0 }, 2*time.Second, time.Millisecond)

	var replacement *Binding[MetricPipeline]
	require.Eventually(t, func() bool {
		replacement, err = pool.Update(target.Stack, SignalMetrics, d, p)
		return err == nil
	}, 3*time.Second, time.Millisecond)
	require.NotSame(t, binding, replacement)
	lease, err = replacement.Acquire(t.Context())
	require.NoError(t, err)
	lease.Release()
}

func TestOTLPFactory_BusyStackRecoversAfterRejection(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(server.Close)
	f := testOTLPFactories(t, server, slog.New(slog.DiscardHandler))
	var elapsed atomic.Int64
	start := time.Now()
	f.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	pool, err := NewPool(f.metrics, poolTestOptions())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, pool.Close(context.Background())) })
	target := testExportTarget(t, f, server.URL, SignalMetrics)
	d, p := otlpMetricSnapshots(t, target)
	binding, err := pool.Update(target.Stack, SignalMetrics, d, p)
	require.NoError(t, err)

	for i, offset := range []time.Duration{0, otlpAuthBackoff - time.Nanosecond, otlpAuthBackoff} {
		elapsed.Store(int64(offset))
		lease, err := binding.Acquire(t.Context())
		require.NoError(t, err)
		histogram, err := lease.Value().Meter(CustomerTraceScope).Int64Histogram(tokenUsage)
		require.NoError(t, err)
		histogram.Record(t.Context(), 1)
		require.NoError(t, lease.Value().ForceFlush(t.Context()))
		lease.Release()
		if i < 2 {
			require.EqualValues(t, 1, hits.Load())
		}
	}
	require.EqualValues(t, 3, hits.Load(), "recovery sends the baseline before the accumulated measurements")
}
