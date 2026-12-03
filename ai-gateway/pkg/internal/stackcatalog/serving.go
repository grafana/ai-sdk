package stackcatalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

const maxBlockedModelIDs = 128

type servingPolicy struct {
	all     bool
	bedrock bool
	blocked map[backendID]int
}

type backendID struct {
	publisher config.VertexPublisher
	model     string
}

func (id backendID) effective() backendID {
	if id.publisher == config.VertexPublisherAnthropic {
		id.model = anthropic.ResolveVertexModelID(id.model)
	}
	return id
}

func (policy servingPolicy) effective(id backendID) backendID {
	if policy.bedrock && strings.HasPrefix(id.model, "arn:") {
		_, id.model, _ = strings.Cut(id.model, "/")
	}
	return id.effective()
}

func (id backendID) qualified() string {
	if id.publisher == "" {
		return id.model
	}
	return string(id.publisher) + "/" + id.model
}

// ServesUnlistedModels reports whether the provider opted in.
func (c Catalog) ServesUnlistedModels(instance string) bool { return c.serving[instance].all }

// AllowsUnlistedModel reports whether the named provider serves the requested backend ID.
func (c Catalog) AllowsUnlistedModel(instance string, publisher config.VertexPublisher, modelID string) bool {
	policy := c.serving[instance]
	if !policy.all || config.ValidatePublicID(modelID) != nil {
		return false
	}
	if c.Providers[instance].Type == providerVertex {
		if config.ValidateVertexTarget(publisher, modelID) != nil {
			return false
		}
	} else if publisher != "" || (policy.bedrock && !config.ValidBedrockTarget(modelID)) {
		return false
	}
	id := backendID{publisher: publisher, model: modelID}
	if config.ValidatePublicID(instance+"/"+id.qualified()) != nil {
		return false
	}
	_, blocked := policy.blocked[policy.effective(id)]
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
		policy := servingPolicy{all: all, bedrock: provider.Type == providerBedrock, blocked: make(map[backendID]int, len(provider.ModelBlocklist))}
		seen := make(map[string]struct{}, len(provider.ModelBlocklist))
		for index, id := range provider.ModelBlocklist {
			path := blocklistPath(name, index)
			if err := config.ValidatePublicID(id); err != nil {
				return nil, fmt.Errorf("modelcatalog: %s: %w", path, err)
			}
			if _, exists := seen[id]; exists {
				return nil, fmt.Errorf("modelcatalog: %s repeats an earlier entry", path)
			}
			seen[id] = struct{}{}
			key := backendID{model: id}
			if provider.Type == providerVertex {
				publisher, model, _ := strings.Cut(id, "/")
				key = backendID{publisher: config.VertexPublisher(publisher), model: model}
				if config.ValidateVertexTarget(key.publisher, key.model) != nil {
					return nil, fmt.Errorf("modelcatalog: %s must be a supported Vertex publisher and model in publisher/model form", path)
				}
			}
			if policy.bedrock && !config.ValidBedrockTarget(id) {
				return nil, fmt.Errorf("modelcatalog: %s must be a Bedrock model or inference profile ID or ARN", path)
			}
			effective := policy.effective(key)
			if _, exists := policy.blocked[effective]; exists && policy.bedrock {
				return nil, fmt.Errorf("modelcatalog: %s repeats an earlier entry", path)
			} else if !exists {
				policy.blocked[effective] = index
			}
		}
		policies[name] = policy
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
	id := backendID{publisher: target.VertexPublisher(), model: target.Model}
	if index, exists := policy.blocked[policy.effective(id)]; exists {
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
		if index, exists := policy.blocked[backendID{model: model}]; exists {
			return fmt.Errorf("modelcatalog: %s.serverFallbacks.models[%d] conflicts with %s", path, i, blocklistPath(target.Provider, index))
		}
	}
	return nil
}

func blocklistPath(name string, index int) string {
	return fmt.Sprintf("providers.%s.modelBlocklist[%d]", name, index)
}
