package customertelemetry

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
)

func TestCatalogMetricView_DimensionsAndOverflow(t *testing.T) {
	instrument := sdkmetric.Instrument{Name: catalogCalls, Kind: sdkmetric.InstrumentKindCounter, Scope: instrumentation.Scope{Name: CustomerTraceScope}}
	view, _ := customerMetricView(instrument)
	for _, kv := range []attribute.KeyValue{attribute.String(catalogName, "two.teams"), attribute.Int(candidatePosition, 8), attribute.String(candidateOutcome, "canceled")} {
		assert.True(t, view.AttributeFilter(kv))
	}
	for _, kv := range []attribute.KeyValue{attribute.String(catalogName, "free text"), attribute.String(candidatePosition, "1"), attribute.Int(candidatePosition, 9), attribute.Int(candidatePosition, 0), attribute.String(candidateOutcome, "error text"), attribute.String("provider", "configured"), attribute.String("api_key", "secret")} {
		assert.False(t, view.AttributeFilter(kv))
	}
	instrument.Scope.Name = "unapproved"
	view, _ = customerMetricView(instrument)
	assert.IsType(t, sdkmetric.AggregationDrop{}, view.Aggregation)
	instrument.Scope.Name = CustomerTraceScope
	instrument.Kind = sdkmetric.InstrumentKindHistogram
	view, _ = customerMetricView(instrument)
	assert.IsType(t, sdkmetric.AggregationDrop{}, view.Aggregation)

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithView(customerMetricView), sdkmetric.WithReader(reader), sdkmetric.WithCardinalityLimit(customerMetricCardinality))
	t.Cleanup(func() { assert.NoError(t, provider.Shutdown(t.Context())) })
	counters, err := newCatalogCounters(provider.Meter(CustomerTraceScope))
	require.NoError(t, err)
	for i := range 100 {
		counters.record(t.Context(), execution.CatalogOutcome{Catalog: fmt.Sprintf("catalog-%d", i), Decisions: []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected}})
	}
	var result metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &result))
	require.Len(t, result.ScopeMetrics, 1)
	require.Len(t, result.ScopeMetrics[0].Metrics, 3)
	for _, m := range result.ScopeMetrics[0].Metrics {
		sum, ok := m.Data.(metricdata.Sum[int64])
		require.True(t, ok)
		require.Len(t, sum.DataPoints, customerMetricCardinality)
		var total, overflow int64
		for _, point := range sum.DataPoints {
			total += point.Value
			if v, ok := point.Attributes.Value("otel.metric.overflow"); ok && v.AsBool() {
				overflow += point.Value
			}
		}
		want := int64(100)
		if m.Name == catalogAttempts {
			want = 200
		}
		assert.Equal(t, want, total)
		assert.Positive(t, overflow)
	}
}
