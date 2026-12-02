package stackcatalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
)

const maxBlockedModelIDs = 128

type servingPolicy struct {
	all     bool
	bedrock bool
	blocked map[string]int
}

// ServesUnlistedModels reports whether the provider opted in.
func (c Catalog) ServesUnlistedModels(instance string) bool { return c.serving[instance].all }

// AllowsUnlistedModel reports whether the named provider serves the exact backend ID.
func (c Catalog) AllowsUnlistedModel(instance, modelID string) bool {
	policy := c.serving[instance]
	if !policy.all || config.ValidatePublicID(modelID) != nil || config.ValidatePublicID(instance+"/"+modelID) != nil || (policy.bedrock && !config.ValidBedrockTarget(modelID)) {
		return false
	}
	_, blocked := policy.blocked[policy.key(modelID)]
	return !blocked
}

func (p servingPolicy) key(id string) string {
	if p.bedrock && strings.HasPrefix(id, "arn:") {
		_, leaf, _ := strings.Cut(id, "/")
		return leaf
	}
	return id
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
		policy := servingPolicy{all: all, bedrock: provider.Type == providerBedrock, blocked: make(map[string]int, len(provider.ModelBlocklist))}
		for index, id := range provider.ModelBlocklist {
			if err := config.ValidatePublicID(id); err != nil {
				return nil, fmt.Errorf("modelcatalog: %s: %w", blocklistPath(name, index), err)
			}
			if policy.bedrock && !config.ValidBedrockTarget(id) {
				return nil, fmt.Errorf("modelcatalog: %s must be a Bedrock model or inference profile ID or ARN", blocklistPath(name, index))
			}
			key := policy.key(id)
			if _, exists := policy.blocked[key]; exists {
				return nil, fmt.Errorf("modelcatalog: %s repeats an earlier entry", blocklistPath(name, index))
			}
			policy.blocked[key] = index
		}
		policies[name] = policy
	}
	conflict := func(target config.Primary) error {
		policy := policies[target.Provider]
		if index, exists := policy.blocked[policy.key(target.Model)]; exists {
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
