package customertelemetry

import (
	"context"
	"io"
	"log"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// RecordingClient binds the SDK's canonical generation span and its metrics to
// independently authorized pools. Complete belongs to the middleware's end
// callback, including when cancellation finishes a stream after the route exits.
func (d *OTLPDelivery) RecordingClient(ctx context.Context, stack Stack) (*agento11y.Client, func()) {
	cache := d.controller.cache
	result := cache.Lookup(ctx, stack)
	if ctx.Err() != nil || result.DestinationOutcome == LookupBudget || result.Policy.Revision() == "" {
		return nil, nil
	}
	cache.mu.Lock()
	entry := cache.entries[stack]
	if cache.closed || entry == nil {
		cache.mu.Unlock()
		return nil, nil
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
		return nil, nil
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
	if meters != nil {
		cfg.MeterProvider = generationMeters{meters.Value()}
	}
	client := agento11y.NewClient(cfg)
	return client, func() {
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = client.Shutdown(shutdown)
		if meters != nil {
			meters.Release()
		}
		if traces != nil {
			traces.Release()
		}
	}
}

func acquireRecordingLease[T any](ctx context.Context, binding *Binding[T]) *Lease[T] {
	if binding == nil {
		return nil
	}
	lease, _ := binding.Acquire(ctx)
	return lease
}
