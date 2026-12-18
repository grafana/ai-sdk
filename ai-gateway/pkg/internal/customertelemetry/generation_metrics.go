package customertelemetry

import (
	"context"
	"sync/atomic"

	"github.com/grafana/agento11y/go/otelgenai"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/clientagent"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

// The SDK's generation instruments include cache and reasoning sub-buckets.
// Apply the Gateway profile before aggregation so those measurements cannot
// collapse into an unlabelled token series when a dimension is filtered.
type generationMeters struct {
	metric.MeterProvider
	canceled *atomic.Bool
}

func (p generationMeters) Meter(name string, _ ...metric.MeterOption) metric.Meter {
	if name != otelgenai.ScopeName {
		return noop.NewMeterProvider().Meter(name)
	}
	return generationMeter{Meter: p.MeterProvider.Meter(name), canceled: p.canceled}
}

type generationMeter struct {
	metric.Meter
	canceled *atomic.Bool
}

func (m generationMeter) Float64Histogram(name string, opts ...metric.Float64HistogramOption) (metric.Float64Histogram, error) {
	if name == "gen_ai.client.operation.time_to_first_chunk" {
		name = timeToFirstToken
	}
	instrument, err := m.Meter.Float64Histogram(name, opts...)
	if err != nil || name != operationDuration {
		return instrument, err
	}
	return durationHistogram{instrument, m.canceled}, nil
}

func (m generationMeter) Int64Histogram(name string, opts ...metric.Int64HistogramOption) (metric.Int64Histogram, error) {
	instrument, err := m.Meter.Int64Histogram(name, opts...)
	if err != nil || name != tokenUsage {
		return instrument, err
	}
	return tokenHistogram{instrument}, nil
}

type tokenHistogram struct{ metric.Int64Histogram }

func (h tokenHistogram) Record(ctx context.Context, n int64, opts ...metric.RecordOption) {
	attrs := metric.NewRecordConfig(opts).Attributes()
	v, ok := attrs.Value(tokenType)
	if !ok || (v.AsString() != "input" && v.AsString() != "output") {
		return
	}
	agent, _ := attrs.Value(agentName)
	opts = append(opts, metric.WithAttributes(
		attribute.String(tokenSemantics, "inclusive"),
		attribute.String(agentName, string(clientagent.BaseAgent(agent.AsString()))),
	))
	h.Int64Histogram.Record(ctx, n, opts...)
}

type durationHistogram struct {
	metric.Float64Histogram
	canceled *atomic.Bool
}

func (h durationHistogram) Record(ctx context.Context, n float64, opts ...metric.RecordOption) {
	attrs := metric.NewRecordConfig(opts).Attributes()
	if _, ok := attrs.Value(errorType); ok {
		category, _ := attrs.Value("error.category")
		class := "provider_error"
		switch category.AsString() {
		case "timeout":
			class = "timeout"
			// The SDK supplies an exemplar context here. The middleware observed the terminal call error.
			if h.canceled.Load() {
				class = "canceled"
			}
		case "rate_limit":
			class = "rate_limited"
		}
		opts = append(opts, metric.WithAttributes(attribute.String(errorType, class)))
	}
	h.Float64Histogram.Record(ctx, n, opts...)
}
