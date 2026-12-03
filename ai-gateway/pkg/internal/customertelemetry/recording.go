package customertelemetry

import (
	"context"
	"io"
	"log"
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
}

// RecordCatalog observes the completed selection under the active generation.
func (r *Recording) RecordCatalog(ctx context.Context, outcome execution.CatalogOutcome) {
	if len(outcome.Decisions) == 0 {
		return
	}
	if r.counters != nil {
		r.counters.record(ctx, outcome)
	}
	markCatalogWinner(trace.SpanFromContext(ctx), outcome)
}

// RecordingClient binds the SDK's canonical generation span and its metrics to
// independently authorized pools. Complete belongs to the middleware's end
// callback, including when cancellation finishes a stream after the route exits.
func (d *OTLPDelivery) RecordingClient(ctx context.Context, stack Stack) *Recording {
	cache := d.controller.cache
	result := cache.Lookup(ctx, stack)
	if ctx.Err() != nil || result.DestinationOutcome == LookupBudget || result.Policy.Revision() == "" {
		return nil
	}
	cache.mu.Lock()
	entry := cache.entries[stack]
	if cache.closed || entry == nil {
		cache.mu.Unlock()
		return nil
	}
	now := cache.now()
	current := cache.result(entry, now)
	var generation *Binding[TracePipeline]
	if current.Policy.Capture(stack, SignalGenerations, now) == CaptureMetadataOnly {
		generation, _ = d.Generations.bindingFor(stack, current)
	}
	var metrics *Binding[MetricPipeline]
	if current.Policy.Allows(stack, SignalMetrics, now) {
		metrics, _ = d.Metrics.bindingFor(stack, current)
	}
	cache.mu.Unlock()

	traces := acquireRecordingLease(ctx, generation)
	meters := acquireRecordingLease(ctx, metrics)
	if traces == nil && meters == nil {
		return nil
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
		cfg.MeterProvider = generationMeters{pipeline}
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

func acquireRecordingLease[T any](ctx context.Context, binding *Binding[T]) *Lease[T] {
	if binding == nil {
		return nil
	}
	lease, _ := binding.Acquire(ctx)
	return lease
}
