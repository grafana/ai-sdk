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
	} else if publisher != "" {
		return false
	}
	id := backendID{publisher: publisher, model: modelID}
	if config.ValidatePublicID(instance+"/"+id.qualified()) != nil {
		return false
	}
	_, blocked := policy.blocked[id.effective()]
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
		policy := servingPolicy{all: all, blocked: make(map[backendID]int, len(provider.ModelBlocklist))}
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
			effective := key.effective()
			if _, exists := policy.blocked[effective]; !exists {
				policy.blocked[effective] = index
			}
		}
		policies[name] = policy
	}
	conflict := func(target config.Primary) error {
		id := backendID{publisher: target.VertexPublisher(), model: target.Model}
		if index, exists := policies[target.Provider].blocked[id.effective()]; exists {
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
