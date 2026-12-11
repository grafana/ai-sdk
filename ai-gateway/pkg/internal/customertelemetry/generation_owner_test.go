package customertelemetry

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestGenerationExporter_ReservesSendBudget(t *testing.T) {
	for _, tc := range []struct {
		name        string
		callBudget  time.Duration
		authority   time.Duration
		wantLookups int32
	}{
		{"separate lookup and send budgets", otlpExportTimeout + ownerLookupBudget, time.Minute, 1},
		{"short caller deadline", otlpExportTimeout, time.Minute, 0},
		{"short destination validity", otlpExportTimeout + ownerLookupBudget, otlpExportTimeout, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups atomic.Int32
			owners := codingagentkeys.NewOwnerLookup(func(ctx context.Context, _ string) (codingagentkeys.Grafana, error) {
				lookups.Add(1)
				<-ctx.Done()
				return nil, ctx.Err()
			})
			gate := newExportGate("", time.Now().Add(tc.authority), otlpExportTimeout)
			defer gate.revoke()
			receiver := generationExportProbe{send: func(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
				deadline, ok := ctx.Deadline()
				assert.True(t, ok)
				assert.Greater(t, time.Until(deadline), otlpExportTimeout-ownerLookupBudget/2)
				assert.LessOrEqual(t, time.Until(deadline), otlpExportTimeout)
				require.Len(t, spans, 1)
				assert.Empty(t, spans[0].(generationSpan).metadata.Owner)
				return nil
			}}
			exporter := generationExporter{SpanExporter: receiver, owners: owners, namespace: "stacks-1", gate: gate}
			ctx, cancel := context.WithTimeout(t.Context(), tc.callBudget)
			defer cancel()
			span := generationSpan{account: codingagentkeys.OwnerAccount{ID: 1, UID: "test-account"}}
			require.NoError(t, exporter.ExportSpans(ctx, []sdktrace.ReadOnlySpan{span}))
			assert.Equal(t, tc.wantLookups, lookups.Load())
		})
	}
}

type generationExportProbe struct {
	sdktrace.SpanExporter
	send func(context.Context, []sdktrace.ReadOnlySpan) error
}

func (p generationExportProbe) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	return p.send(ctx, spans)
}
