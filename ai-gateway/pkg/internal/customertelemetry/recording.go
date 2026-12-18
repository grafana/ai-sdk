package customertelemetry

import (
	"context"
	"errors"
	"io"
	"log"
	"sync/atomic"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// Recording owns one call's independently authorized customer signals.
type Recording struct {
	Client   *agento11y.Client
	Complete func()
	counters *catalogCounters
	canceled atomic.Bool
}

// RecordCatalog counts candidate decisions and annotates the customer generation, if present.
func (r *Recording) RecordCatalog(ctx context.Context, outcome execution.CatalogOutcome) {
	if len(outcome.Decisions) == 0 {
		return
	}
	if r.counters != nil {
		r.counters.record(ctx, outcome)
	}
	if r.Client != nil {
		markCatalogWinner(trace.SpanFromContext(ctx), outcome)
	}
}

// MarkCanceled preserves the terminal cancellation decision for the duration histogram.
func (r *Recording) MarkCanceled() { r.canceled.Store(true) }

// RecordingClient binds the SDK's canonical generation span and its metrics to
// independently authorized pools. With routingCountersOnly it leases the
// shared metric pipeline solely for catalog counters and returns no SDK client.
// The caller owns Complete.
func (d *OTLPDelivery) RecordingClient(ctx context.Context, stack Stack, routingCountersOnly bool) *Recording {
	cache := d.controller.cache
	result := cache.Lookup(ctx, stack)
	if ctx.Err() != nil {
		d.omit("all", acquisitionReason(ctx.Err()))
		return nil
	}
	if result.DestinationOutcome == LookupBudget || result.Policy.Revision() == "" {
		outcome := result.DestinationOutcome
		if outcome != LookupBudget && result.Policy.Revision() == "" {
			outcome = result.PolicyOutcome
		}
		if outcome == LookupCapacity {
			d.omit("all", "cache_capacity")
		} else {
			d.omit("all", string(outcome))
		}
		return nil
	}
	cache.mu.Lock()
	entry := cache.entries[stack]
	if cache.closed || entry == nil {
		reason := "not-ready"
		if cache.closed {
			reason = "closed"
		}
		cache.mu.Unlock()
		d.omit("all", reason)
		return nil
	}
	now := cache.now()
	current := cache.result(entry, now)
	generationAllowed := current.Policy.Capture(stack, SignalGenerations, now) == CaptureMetadataOnly
	var generationErr, metricsErr error
	var generation *Binding[TracePipeline]
	if !routingCountersOnly && generationAllowed {
		generation, generationErr = d.Generations.bindingFor(stack, current)
	}
	var metrics *Binding[MetricPipeline]
	if current.Policy.Allows(stack, SignalMetrics, now) {
		metrics, metricsErr = d.Metrics.bindingFor(stack, current)
	}
	cache.mu.Unlock()

	if generation == nil && metrics == nil && generationErr == nil && metricsErr == nil {
		if !routingCountersOnly || !generationAllowed {
			d.omit("all", string(LookupNotReady))
		}
		return nil
	}
	traces := acquireRecordingLease(ctx, d, SignalGenerations, generation, generationErr)
	meters := acquireRecordingLease(ctx, d, SignalMetrics, metrics, metricsErr)
	if traces == nil && meters == nil {
		return nil
	}
	if routingCountersOnly {
		pipeline := meters.Value()
		return &Recording{counters: &pipeline.catalog, Complete: meters.Release}
	}
	cfg := agento11y.Config{
		GenerationExport:           agento11y.GenerationExportConfig{Protocol: agento11y.GenerationExportProtocolOTel, QueueSize: 1, BatchSize: 1},
		EnableExperimentalFeatures: new(true),
		ContentCapture:             agento11y.ContentCaptureModeMetadataOnly,
		TracerProvider:             tracenoop.NewTracerProvider(),
		MeterProvider:              metricnoop.NewMeterProvider(),
		Logger:                     log.New(io.Discard, "", 0),
	}
	if traces != nil {
		cfg.TracerProvider = traces.Value()
	}
	out := &Recording{}
	if meters != nil {
		pipeline := meters.Value()
		cfg.MeterProvider = generationMeters{pipeline, &out.canceled}
		out.counters = &pipeline.catalog
	}
	out.Client = agento11y.NewClient(cfg)
	out.Complete = func() {
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = out.Client.Shutdown(shutdown)
		if meters != nil {
			meters.Release()
		}
		if traces != nil {
			traces.Release()
		}
	}
	return out
}

func acquireRecordingLease[T any](ctx context.Context, d *OTLPDelivery, signal Signal, binding *Binding[T], err error) *Lease[T] {
	var lease *Lease[T]
	if binding != nil && err == nil {
		lease, err = binding.Acquire(ctx)
	}
	if err != nil {
		d.omit(string(signal), acquisitionReason(err))
	}
	return lease
}

func (d *OTLPDelivery) omit(signal, reason string) {
	if d.observeOmission != nil {
		d.observeOmission(signal, reason)
	}
}

func acquisitionReason(err error) string {
	switch {
	case errors.Is(err, ErrPoolCapacity):
		return "pool_capacity"
	case errors.Is(err, ErrPoolClosed):
		return "closed"
	case errors.Is(err, ErrPoolTimeout):
		return "build_timeout"
	case errors.Is(err, ErrBuild):
		return "build"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	default:
		return "binding"
	}
}
