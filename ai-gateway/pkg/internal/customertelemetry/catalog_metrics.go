package customertelemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/fallback"
)

const (
	catalogCalls      = "grafana.gateway.catalog.call.count"
	catalogAttempts   = "grafana.gateway.catalog.attempt.count"
	catalogFallbacks  = "grafana.gateway.catalog.fallback.count"
	catalogName       = "gateway.catalog"
	candidatePosition = "gateway.candidate.position"
	candidateOutcome  = "gateway.candidate.outcome"
)

func catalogCounterView(i sdkmetric.Instrument) (sdkmetric.Stream, bool) {
	var unit, description string
	switch i.Name {
	case catalogCalls:
		unit, description = "{call}", "Catalog invocations with an observed candidate decision"
	case catalogAttempts:
		unit, description = "{attempt}", "Candidate decisions in stack catalog invocations"
	case catalogFallbacks:
		unit, description = "{call}", "Catalog invocations that reached a second candidate"
	default:
		return sdkmetric.Stream{}, false
	}
	if i.Kind != sdkmetric.InstrumentKindCounter || i.Scope.Name != CustomerTraceScope {
		return sdkmetric.Stream{Aggregation: sdkmetric.AggregationDrop{}}, true
	}
	return sdkmetric.Stream{Name: i.Name, Unit: unit, Description: description, Aggregation: sdkmetric.AggregationSum{}, AttributeFilter: catalogDimension}, true
}

func catalogDimension(kv attribute.KeyValue) bool {
	switch kv.Key {
	case catalogName:
		name := kv.Value.AsString()
		return kv.Value.Type() == attribute.STRING && execution.ValidCatalogName(name)
	case candidatePosition:
		return kv.Value.Type() == attribute.INT64 && kv.Value.AsInt64() >= 1 && kv.Value.AsInt64() <= config.MaxProviderAttempts
	case candidateOutcome:
		if kv.Value.Type() != attribute.STRING {
			return false
		}
		switch fallback.AttemptOutcome(kv.Value.AsString()) {
		case fallback.AttemptSelected, fallback.AttemptFailed, fallback.AttemptCanceled:
			return true
		}
	}
	return false
}

type catalogCounters struct {
	calls, attempts, fallbacks metric.Int64Counter
}

func newCatalogCounters(meter metric.Meter) (catalogCounters, error) {
	calls, err := meter.Int64Counter(catalogCalls, metric.WithUnit("{call}"))
	if err != nil {
		return catalogCounters{}, err
	}
	attempts, err := meter.Int64Counter(catalogAttempts, metric.WithUnit("{attempt}"))
	if err != nil {
		return catalogCounters{}, err
	}
	fallbacks, err := meter.Int64Counter(catalogFallbacks, metric.WithUnit("{call}"))
	if err != nil {
		return catalogCounters{}, err
	}
	return catalogCounters{calls, attempts, fallbacks}, nil
}

func (c catalogCounters) record(ctx context.Context, selection execution.CatalogOutcome) {
	for i, decision := range selection.Decisions {
		attrs := []attribute.KeyValue{attribute.Int(candidatePosition, i+1), attribute.String(candidateOutcome, string(decision))}
		if selection.Catalog != "" {
			attrs = append(attrs, attribute.String(catalogName, selection.Catalog))
		}
		labels := metric.WithAttributes(attrs...)
		c.attempts.Add(ctx, 1, labels)
		if i == len(selection.Decisions)-1 {
			c.calls.Add(ctx, 1, labels)
			if i > 0 {
				c.fallbacks.Add(ctx, 1, labels)
			}
		}
	}
}
