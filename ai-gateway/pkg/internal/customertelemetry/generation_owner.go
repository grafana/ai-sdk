package customertelemetry

import (
	"context"
	"slices"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	ownerAccountID    = "gateway.internal.owner.account_id"
	ownerAccountUID   = "gateway.internal.owner.account_uid"
	ownerLookupBudget = 500 * time.Millisecond
)

// MarkOwnerAccount stages the account on the isolated generation span. The
// projection strips these attributes before anything is sent over the wire.
func MarkOwnerAccount(ctx context.Context, account codingagentkeys.OwnerAccount) {
	if account.ID != 0 {
		trace.SpanFromContext(ctx).SetAttributes(
			attribute.Int64(ownerAccountID, account.ID),
			attribute.String(ownerAccountUID, account.UID),
		)
	}
}

type generationExporter struct {
	sdktrace.SpanExporter
	namespace string
	owners    *codingagentkeys.OwnerLookup
	gate      *ExportGate
}

func (e generationExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	enrichment, release, err := e.gate.operation(ctx)
	if err != nil {
		return exportError(err)
	}
	defer release()
	lookup, cancel := context.WithTimeout(enrichment, ownerLookupBudget)
	defer cancel()
	var projected []sdktrace.ReadOnlySpan
	for i, span := range spans {
		if gen, ok := span.(generationSpan); ok && gen.account.ID != 0 {
			if projected == nil {
				projected = slices.Clone(spans)
			}
			gen.metadata.Owner = e.owners.Resolve(lookup, e.namespace, gen.account)
			projected[i] = gen
		}
	}
	if projected == nil {
		projected = spans
	}
	return e.SpanExporter.ExportSpans(ctx, projected)
}
