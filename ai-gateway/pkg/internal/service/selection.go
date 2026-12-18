package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/byok"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativeoptions"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
)

// BYOKOptions enables request-scoped accounts for BYOK callers.
type BYOKOptions struct {
	// Client is the shared model HTTP client for request accounts.
	Client *http.Client
	// Endpoints are the custom endpoints a request account may use.
	Endpoints outbound.CustomEndpoints
	// Factory gives the request accounts' chain its logical identity.
	Factory ModelFactory
}

// BYOKIdentity is the [ModelFactory] of request accounts: the selected
// account's provider and the requested model selector.
func BYOKIdentity(requestID string, lower provider.LanguageModel) (provider.LanguageModel, error) {
	return middleware.Wrap(middleware.WrapOptions{Model: lower, ProviderID: lower.Provider(), ModelID: requestID}), nil
}

// ConfiguredModels resolves configured models and composes a request's routed
// chain over their candidates. [Catalog] implements it.
type ConfiguredModels interface {
	catalog.ModelResolver
	selectRouted(ctx context.Context, id string, controls routing.Controls) (execution.Selection, error)
}

// NewSelector returns the selector for every access mode. Configured callers
// resolve through models, and their routing controls compose a request chain
// over configured candidates. BYOK callers, when byokOptions is set, build a
// model from the request accounts and routing controls. Catalog callers, when
// stackOptions is set, select from the stack catalog their catalog route
// serves. Every other caller fails with [execution.ErrAccountAccess]. It
// returns nil for nil models.
func NewSelector(models ConfiguredModels, byokOptions *BYOKOptions, stackOptions *StackCatalogOptions) execution.RequestSelector {
	selectConfigured := execution.CatalogSelector(models)
	if selectConfigured == nil {
		return nil
	}
	return func(ctx context.Context, id string, options provider.CallOptions, gateway json.RawMessage) (execution.Selection, error) {
		caller, _ := gatewayauth.CallerFromContext(ctx)
		switch {
		case caller.AccountAccess() == gatewayauth.ConfiguredAccounts:
			if err := nativeoptions.CheckResponsesStorage(options.ProviderOptions); err != nil {
				return execution.Selection{}, err
			}
			controls, err := routing.Decode(gateway, routing.ConfiguredAccess)
			if err != nil {
				return execution.Selection{}, err
			}
			if controls.Routed() {
				return models.selectRouted(ctx, id, controls)
			}
			return selectConfigured(ctx, id, options, nil)
		case caller.AccountAccess() == gatewayauth.RequestBYOK && byokOptions != nil:
			controls, err := routing.Decode(gateway, routing.RequestAccountAccess)
			if err != nil {
				return execution.Selection{}, err
			}
			return selectBYOK(ctx, id, controls, *byokOptions)
		case caller.AccountAccess() == gatewayauth.CatalogAccounts && stackOptions != nil:
			stack, ok := StackCatalogFromContext(ctx)
			if !ok {
				return execution.Selection{}, execution.ErrAccountAccess
			}
			return SelectStackCatalog(ctx, stack, id, gateway, *stackOptions)
		default:
			return execution.Selection{}, execution.ErrAccountAccess
		}
	}
}

func selectBYOK(ctx context.Context, id string, controls routing.Controls, options BYOKOptions) (execution.Selection, error) {
	request, err := byok.DecodeRequest(ctx, id, controls, options.Endpoints)
	switch {
	case errors.Is(err, byok.ErrInvalidSelector):
		return execution.Selection{}, execution.ErrInvalidBYOKSelector
	case errors.Is(err, byok.ErrBedrockSessionToken):
		return execution.Selection{}, execution.ErrBedrockSessionToken
	case errors.Is(err, byok.ErrInvalidRequest):
		return execution.Selection{}, execution.ErrInvalidBYOK
	case err != nil:
		return execution.Selection{}, err
	}
	placements, err := routing.Compose(request.Groups(), controls.Only, controls.Order, config.MaxProviderAttempts)
	if err != nil {
		return execution.Selection{}, err
	}
	lower, err := byok.New(request, placements, options.Client)
	if err != nil {
		return execution.Selection{}, err
	}
	model, err := options.Factory(id, lower)
	if err != nil {
		return execution.Selection{}, err
	}
	expected := make([]execution.ExpectedAttempt, len(placements))
	for i, placement := range placements {
		destination := request.Destinations[placement.Group]
		expected[i] = execution.ExpectedAttempt{
			ModelID:     destination.Selector(),
			Destination: catalog.ConfiguredCandidate{Provider: string(destination.Provider), Publisher: destination.Publisher, ModelID: destination.Model},
		}
	}
	return execution.AccountSelection(id, model, expected), nil
}
