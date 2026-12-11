package service

import (
	"context"
	"errors"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
	"github.com/grafana/ai-sdk/provider"
)

var errMissingRoute = errors.New("gateway service: resolved model has no configured route")

// routedGroup is one model of a routed chain: the name it was requested by,
// its canonical ID, and its candidates and their descriptors in configured
// order.
type routedGroup struct {
	name             string
	canonical        string
	candidates       []catalog.ConfiguredCandidate
	descriptors      []config.Primary
	listedStackModel bool
}

// resolveGroups resolves the requested model and each models entry, in order.
// An unknown requested model fails with resolve's error, and an unknown models
// entry with [execution.ErrUnknownFallbackModel].
func resolveGroups(id string, models []string, resolve func(name string) (routedGroup, error)) ([]routedGroup, error) {
	requested, err := resolve(id)
	if err != nil {
		return nil, err
	}
	groups := make([]routedGroup, 0, len(models)+1)
	groups = append(groups, requested)
	for _, name := range models {
		group, err := resolve(name)
		switch {
		case errors.Is(err, catalog.ErrUnknownModel):
			return nil, execution.ErrUnknownFallbackModel
		case err != nil:
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// composeRoute composes the attempt chain of groups under controls and returns
// it with the attempt expected at each position. place returns the physical
// model of one group's candidate; physical attempts are recorded to sink.
func composeRoute(groups []routedGroup, controls routing.Controls, place func(group routedGroup, candidate int) (provider.LanguageModel, error), sink *PhysicalAttemptSink) (provider.LanguageModel, []execution.ExpectedAttempt, error) {
	placements, expected, err := planRoute(groups, controls)
	if err != nil {
		return nil, nil, err
	}
	candidates := make([]provider.LanguageModel, 0, len(placements))
	descriptors := make([]config.Primary, 0, len(placements))
	for _, placement := range placements {
		group := groups[placement.Group]
		candidate, err := place(group, placement.Candidate)
		if err != nil {
			return nil, nil, err
		}
		candidates = append(candidates, candidate)
		descriptors = append(descriptors, group.descriptors[placement.Candidate])
	}
	lower, err := composeCandidates(candidates, descriptors, sink)
	if err != nil {
		return nil, nil, err
	}
	return lower, expected, nil
}

// planRoute composes the attempt chain of groups under controls' only and
// order, bounded by the provider attempt bound, and returns its placements
// with the attempt expected at each.
func planRoute(groups []routedGroup, controls routing.Controls) ([]routing.Placement, []execution.ExpectedAttempt, error) {
	routingGroups := make([]routing.Group, len(groups))
	for i, group := range groups {
		routingGroups[i] = routing.Group{Key: group.canonical, Candidates: make([]routing.Candidate, len(group.candidates))}
		for j, identity := range group.candidates {
			destination := group.descriptors[j].DestinationModel()
			routingGroups[i].Candidates[j] = routing.Candidate{Provider: identity.Provider, Destination: identity.ProviderInstance + "\x00" + destination, Publisher: identity.Publisher}
		}
	}
	placements, err := routing.Compose(routingGroups, controls.Only, controls.Order, config.MaxProviderAttempts)
	if err != nil {
		return nil, nil, err
	}
	expected := make([]execution.ExpectedAttempt, len(placements))
	for i, placement := range placements {
		group := groups[placement.Group]
		expected[i] = execution.ExpectedAttempt{ModelID: group.name, CanonicalID: group.canonical, Destination: group.candidates[placement.Candidate], ListedStackModel: group.listedStackModel}
	}
	return placements, expected, nil
}

func unlistedGroup(file config.File, name string) (routedGroup, error) {
	instance, model, qualified := strings.Cut(name, "/")
	candidate, allowed := unlistedCandidate(file, instance, model)
	if !qualified || !allowed {
		return routedGroup{}, &catalog.UnknownModelError{ModelID: name}
	}
	return routedGroup{
		name: name, canonical: name,
		descriptors: []config.Primary{{Provider: instance, Model: model}},
		candidates:  []catalog.ConfiguredCandidate{candidate},
	}, nil
}

func unlistedCandidate(file config.File, instance, model string) (catalog.ConfiguredCandidate, bool) {
	if !file.AllowsUnlistedModel(instance, model) {
		return catalog.ConfiguredCandidate{}, false
	}
	configured := file.Providers[instance]
	return catalog.ConfiguredCandidate{ProviderInstance: instance, Provider: providerSlug(configured.Type, configured.ProviderName), ModelID: model}, true
}

// selectRouted composes the requested and explicit fallback models, constructing
// only the unlisted candidates that survive planning.
func (c *Catalog) selectRouted(ctx context.Context, id string, controls routing.Controls) (execution.Selection, error) {
	groups, err := resolveGroups(id, controls.Models, func(name string) (routedGroup, error) {
		model, err := c.Catalog.ResolveModel(ctx, name)
		if errors.Is(err, catalog.ErrUnknownModel) {
			return unlistedGroup(c.unlisted, name)
		}
		if err != nil {
			return routedGroup{}, err
		}
		route, ok := c.routes[model.ID]
		if !ok || len(route.candidates) != len(model.Candidates) {
			return routedGroup{}, errMissingRoute
		}
		return routedGroup{name: name, canonical: model.ID, candidates: model.Candidates, descriptors: route.descriptors}, nil
	})
	if err != nil {
		return execution.Selection{}, err
	}
	lower, expected, err := composeRoute(groups, controls, func(group routedGroup, candidate int) (provider.LanguageModel, error) {
		if route, listed := c.routes[group.canonical]; listed {
			return route.candidates[candidate], nil
		}
		return c.buildUnlisted(group.descriptors[candidate])
	}, c.physical)
	if err != nil {
		return execution.Selection{}, err
	}
	model, err := c.factory(groups[0].canonical, lower)
	if err != nil {
		return execution.Selection{}, err
	}
	return execution.ConfiguredSelection(groups[0].canonical, model, expected), nil
}
