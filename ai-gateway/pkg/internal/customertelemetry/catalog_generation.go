package customertelemetry

import (
	"encoding/json"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	candidateProvider = "gateway.candidate.provider_instance"
	candidateModel    = "gateway.candidate.model"
)

// markCatalogWinner sets only identifiers projected from the selected route.
// The generation processor assembles the customer metadata document at export.
func markCatalogWinner(span trace.Span, outcome execution.CatalogOutcome) {
	n := len(outcome.Decisions)
	if n == 0 || outcome.Decisions[n-1] != fallback.AttemptSelected || !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.Int(candidatePosition, n))
	if outcome.Catalog != "" {
		span.SetAttributes(attribute.String(catalogName, outcome.Catalog))
	}
	if outcome.ProviderInstance != "" {
		span.SetAttributes(attribute.String(candidateProvider, outcome.ProviderInstance))
	}
	if outcome.Model != "" {
		span.SetAttributes(attribute.String(candidateModel, outcome.Model))
	}
}

type generationMetadata struct {
	CaptureMode string `json:"agento11y.sdk.content_capture_mode"`
	Catalog     string `json:"gateway.catalog,omitempty"`
	Position    int64  `json:"gateway.candidate.position,omitempty"`
	Provider    string `json:"gateway.candidate.provider_instance,omitempty"`
	Model       string `json:"gateway.candidate.model,omitempty"`
	Owner       string `json:"agento11y.user.id,omitempty"`
}

func catalogGenerationMetadata(attrs []attribute.KeyValue) generationMetadata {
	var winner generationMetadata
	for _, kv := range attrs {
		switch kv.Key {
		case candidatePosition:
			if catalogDimension(kv) {
				winner.Position = kv.Value.AsInt64()
			}
		case catalogName, candidateProvider:
			if kv.Value.Type() == attribute.STRING && execution.ValidCatalogName(kv.Value.AsString()) {
				if kv.Key == catalogName {
					winner.Catalog = kv.Value.AsString()
				} else {
					winner.Provider = kv.Value.AsString()
				}
			}
		case candidateModel:
			if kv.Value.Type() == attribute.STRING && execution.ValidCatalogModel(kv.Value.AsString()) {
				winner.Model = kv.Value.AsString()
			}
		}
	}
	if winner.Position == 0 {
		winner = generationMetadata{}
	}
	winner.CaptureMode = "metadata_only"
	return winner
}

func (m generationMetadata) attribute() attribute.KeyValue {
	encoded, _ := json.Marshal(m)
	return attribute.String("agento11y.generation.metadata", string(encoded))
}
