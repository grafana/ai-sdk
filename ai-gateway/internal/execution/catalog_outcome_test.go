package execution

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/fallback"
)

func TestSelection_CatalogOutcome(t *testing.T) {
	const secret = "dummy-catalog-key"
	for _, tc := range []struct {
		name                              string
		source                            Source
		catalog, instance, model          string
		listed                            bool
		decisions                         []fallback.AttemptOutcome
		wantName, wantProvider, wantModel string
	}{
		{"primary", SourceStackCatalog, "team", "first", "configured-v1", true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "team", "first", "configured-v1"},
		{"secondary", SourceStackCatalog, "team", "backup", "configured-v2", true, []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected}, "team", "backup", "configured-v2"},
		{"exhausted", SourceStackCatalog, "team", "last", "configured", true, []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptFailed}, "team", "", ""},
		{"canceled", SourceStackCatalog, "team", "first", "configured", true, []fallback.AttemptOutcome{fallback.AttemptCanceled}, "team", "", ""},
		{"unlisted model", SourceStackCatalog, "team", "first", "from-request", false, []fallback.AttemptOutcome{fallback.AttemptSelected}, "team", "first", ""},
		{"credential overlap", SourceStackCatalog, secret, secret + "-instance", secret + "-model", true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "", "", ""},
		{"free text", SourceStackCatalog, "a b", "first", "arbitrary text", true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "", "first", ""},
		{"oversized", SourceStackCatalog, strings.Repeat("x", 254), "first", strings.Repeat("x", 97), true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "", "first", ""},
		{"operator", SourceOperatorCatalog, "team", "first", "private", true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "", "", ""},
		{"byok", SourceRequestBYOK, "team", "first", "private", true, []fallback.AttemptOutcome{fallback.AttemptSelected}, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expected []ExpectedAttempt
			for range tc.decisions {
				expected = append(expected, ExpectedAttempt{ModelID: "alias", CanonicalID: "logical", Destination: catalog.ConfiguredCandidate{Provider: "native", ProviderInstance: tc.instance, ModelID: tc.model}, ListedStackModel: tc.listed})
			}
			s := StackCatalogSelection("logical", tc.catalog, &generateModel{}, expected, []string{secret})
			s.Source = tc.source
			s.capture = newAttemptCapture("alias", s, NewSummaryRedactor(s.keys))
			assert.Empty(t, s.CatalogOutcome(nil).Decisions)
			assert.Empty(t, s.CatalogOutcome(context.Canceled).Decisions)
			s.capture.enter()
			for i, decision := range tc.decisions {
				s.capture.observe(context.Background(), fallback.Attempt{Index: i + 1, Outcome: decision, WillFallback: i+1 < len(tc.decisions), SourceErr: errors.New("provider error text " + secret)})
			}
			got := s.CatalogOutcome(nil)
			if tc.source != SourceStackCatalog {
				require.Empty(t, got.Decisions)
				return
			}
			assert.Equal(t, tc.decisions, got.Decisions)
			assert.Equal(t, tc.wantName, got.Catalog)
			assert.Equal(t, tc.wantProvider, got.ProviderInstance)
			assert.Equal(t, tc.wantModel, got.Model)
		})
	}
}

func TestSelection_CanceledBetweenCatalogCandidates(t *testing.T) {
	dst := catalog.ConfiguredCandidate{Provider: "native", ModelID: "model", ProviderInstance: "first"}
	s := StackCatalogSelection("logical", "team", &generateModel{}, []ExpectedAttempt{{Destination: dst}, {Destination: dst}}, nil)
	s.capture = newAttemptCapture("logical", s, SummaryRedactor{})
	s.capture.enter()
	s.capture.observe(t.Context(), fallback.Attempt{Index: 1, Outcome: fallback.AttemptFailed, WillFallback: true})
	assert.Equal(t, CatalogOutcome{Catalog: "team", Decisions: []fallback.AttemptOutcome{fallback.AttemptFailed}}, s.CatalogOutcome(context.Canceled))
}
