package stackcatalog

import (
	"fmt"
	"maps"
	"slices"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

const maxBlockedModelIDs = 128

type servingPolicy struct {
	all           bool
	blocked       map[string]int
	vertexBlocked map[string]int
}

func (p servingPolicy) blockedIndex(modelID string) (int, bool) {
	if index, ok := p.blocked[modelID]; ok {
		return index, true
	}
	if len(p.vertexBlocked) > 0 {
		index, ok := p.vertexBlocked[anthropic.ResolveVertexModelID(modelID)]
		return index, ok
	}
	return 0, false
}

// ServesUnlistedModels reports whether the provider opted in.
func (c Catalog) ServesUnlistedModels(instance string) bool { return c.serving[instance].all }

// AllowsUnlistedModel reports whether the named provider serves the exact backend ID.
func (c Catalog) AllowsUnlistedModel(instance, modelID string) bool {
	policy := c.serving[instance]
	if !policy.all || config.ValidatePublicID(modelID) != nil || config.ValidatePublicID(instance+"/"+modelID) != nil {
		return false
	}
	if c.Providers[instance].Type == providerVertex && !config.ValidVertexModelID(modelID) {
		return false
	}
	_, blocked := policy.blockedIndex(modelID)
	return !blocked
}

func parseServingPolicies(spec v1alpha1.Spec, file config.File) (map[string]servingPolicy, error) {
	policies := make(map[string]servingPolicy)
	for _, name := range slices.Sorted(maps.Keys(spec.Providers)) {
		provider := spec.Providers[name]
		all := provider.ServeAllModels != nil && *provider.ServeAllModels
		if !all && len(provider.ModelBlocklist) == 0 {
			continue
		}
		if len(provider.ModelBlocklist) > maxBlockedModelIDs {
			return nil, fmt.Errorf("modelcatalog: providers.%s.modelBlocklist allows at most %d entries", name, maxBlockedModelIDs)
		}
		policy := servingPolicy{all: all, blocked: make(map[string]int, len(provider.ModelBlocklist))}
		if provider.Type == providerVertex {
			policy.vertexBlocked = make(map[string]int, len(provider.ModelBlocklist))
		}
		for index, id := range provider.ModelBlocklist {
			if err := config.ValidatePublicID(id); err != nil {
				return nil, fmt.Errorf("modelcatalog: %s: %w", blocklistPath(name, index), err)
			}
			if _, exists := policy.blocked[id]; exists {
				return nil, fmt.Errorf("modelcatalog: %s repeats an earlier entry", blocklistPath(name, index))
			}
			policy.blocked[id] = index
			if policy.vertexBlocked != nil {
				resolved := anthropic.ResolveVertexModelID(id)
				if _, exists := policy.vertexBlocked[resolved]; !exists {
					policy.vertexBlocked[resolved] = index
				}
			}
		}
		policies[name] = policy
	}
	conflict := func(target config.Primary) error {
		if index, exists := policies[target.Provider].blockedIndex(target.Model); exists {
			return fmt.Errorf("modelcatalog: %s conflicts with a listed target", blocklistPath(target.Provider, index))
		}
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(file.Models)) {
		model := file.Models[id]
		if err := conflict(model.Primary); err != nil {
			return nil, err
		}
		for _, target := range model.Fallback {
			if err := conflict(target); err != nil {
				return nil, err
			}
		}
	}
	return policies, nil
}

func blocklistPath(name string, index int) string {
	return fmt.Sprintf("providers.%s.modelBlocklist[%d]", name, index)
}
