package stackcatalog

import (
	"fmt"
	"maps"
	"slices"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
)

const maxBlockedModelIDs = 128

type servingPolicy struct {
	all     bool
	blocked map[string]int
}

// ServesUnlistedModels reports whether the provider opted in.
func (c Catalog) ServesUnlistedModels(instance string) bool { return c.serving[instance].all }

// AllowsUnlistedModel reports whether the named provider serves the exact backend ID.
func (c Catalog) AllowsUnlistedModel(instance, modelID string) bool {
	policy := c.serving[instance]
	_, blocked := policy.blocked[modelID]
	return policy.all && !blocked && config.ValidatePublicID(modelID) == nil && config.ValidatePublicID(instance+"/"+modelID) == nil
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
		blocked := make(map[string]int, len(provider.ModelBlocklist))
		for index, id := range provider.ModelBlocklist {
			if err := config.ValidatePublicID(id); err != nil {
				return nil, fmt.Errorf("modelcatalog: %s: %w", blocklistPath(name, index), err)
			}
			if _, exists := blocked[id]; exists {
				return nil, fmt.Errorf("modelcatalog: %s repeats an earlier entry", blocklistPath(name, index))
			}
			blocked[id] = index
		}
		policies[name] = servingPolicy{all: all, blocked: blocked}
	}
	for _, id := range slices.Sorted(maps.Keys(file.Models)) {
		model := file.Models[id]
		if err := policies[model.Primary.Provider].checkTarget(model.Primary, "models."+id+".primary"); err != nil {
			return nil, err
		}
		for i, target := range model.Fallback {
			if err := policies[target.Provider].checkTarget(target, fmt.Sprintf("models.%s.fallback[%d]", id, i)); err != nil {
				return nil, err
			}
		}
	}
	return policies, nil
}

func (policy servingPolicy) checkTarget(target config.Primary, path string) error {
	if index, exists := policy.blocked[target.Model]; exists {
		return fmt.Errorf("modelcatalog: %s conflicts with a listed target", blocklistPath(target.Provider, index))
	}
	fallbacks := target.ServerFallbacks
	if len(policy.blocked) == 0 || fallbacks == nil {
		return nil
	}
	if fallbacks.AllowDefault {
		return fmt.Errorf("modelcatalog: %s.serverFallbacks.allowDefault is incompatible with providers.%s.modelBlocklist", path, target.Provider)
	}
	for i, model := range fallbacks.Models {
		if index, exists := policy.blocked[model]; exists {
			return fmt.Errorf("modelcatalog: %s.serverFallbacks.models[%d] conflicts with %s", path, i, blocklistPath(target.Provider, index))
		}
	}
	return nil
}

func blocklistPath(name string, index int) string {
	return fmt.Sprintf("providers.%s.modelBlocklist[%d]", name, index)
}
