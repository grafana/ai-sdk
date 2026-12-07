package execution

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/grafana/ai-sdk/fallback"
)

// CatalogOutcome contains routing decisions and customer-safe identifiers for
// one stack catalog invocation. The final decision identifies the serving
// position only when the chain selected a candidate.
type CatalogOutcome struct {
	Catalog          string
	Decisions        []fallback.AttemptOutcome
	ProviderInstance string
	Model            string
}

var (
	catalogLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	catalogModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,95}$`)
)

// ValidCatalogName reports whether a catalog name or provider instance fits the
// customer recording profile.
func ValidCatalogName(name string) bool { return len(name) <= 63 && catalogLabel.MatchString(name) }

// ValidCatalogModel reports whether a configured backend ID fits the customer
// recording profile.
func ValidCatalogModel(id string) bool { return len(id) <= 96 && catalogModel.MatchString(id) }

// WithoutCustomerCatalogIdentifiers keeps routing decisions but omits optional
// customer identifiers when the caller cannot fully read saved credential fields.
func (s Selection) WithoutCustomerCatalogIdentifiers() Selection {
	s.omitCustomerCatalogIdentifiers = true
	return s
}

// CatalogOutcome projects decisions at model return, including stream setup.
// Unlisted model IDs, provider responses and failure details are excluded.
func (s Selection) CatalogOutcome(err error) (out CatalogOutcome) {
	if s.Source != SourceStackCatalog || s.capture == nil {
		return CatalogOutcome{}
	}
	defer func() {
		if recover() != nil {
			out = CatalogOutcome{}
		}
	}()
	entered, observed := s.capture.observed()
	attempts := s.capture.candidateDecisions(entered, observed, err)
	if len(attempts) == 0 || len(attempts) > len(s.expected) {
		return CatalogOutcome{}
	}
	out = CatalogOutcome{
		Catalog:   s.catalogIdentifier(s.Catalog, ValidCatalogName),
		Decisions: make([]fallback.AttemptOutcome, len(attempts)),
	}
	for i, attempt := range attempts {
		if i == len(attempts)-1 && attempt.Outcome == fallback.AttemptFailed && attempt.WillFallback &&
			(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			attempt.WillFallback = false
		}
		if !validDecision(attempt, i, len(attempts)) {
			return CatalogOutcome{}
		}
		out.Decisions[i] = attempt.Outcome
	}
	last := len(attempts) - 1
	if attempts[last].Outcome == fallback.AttemptSelected {
		winner := s.expected[last]
		out.ProviderInstance = s.catalogIdentifier(winner.Destination.ProviderInstance, ValidCatalogName)
		if winner.ListedStackModel {
			out.Model = s.catalogIdentifier(winner.Destination.ModelID, ValidCatalogModel)
		}
	}
	return out
}

func (s Selection) catalogIdentifier(value string, allowed func(string) bool) string {
	if s.omitCustomerCatalogIdentifiers || !allowed(value) {
		return ""
	}
	for _, key := range s.capture.redactor.keys {
		if strings.Contains(value, key) {
			return ""
		}
	}
	return value
}
