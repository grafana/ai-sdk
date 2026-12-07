package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/grafana/ai-sdk/providers/anthropic"
)

const maxBlockedModelIDs = 128

// AllowsUnlistedModel reports whether the named provider serves the exact backend ID.
func (file File) AllowsUnlistedModel(instance, modelID string) bool {
	provider := file.Providers[instance]
	switch provider.Type {
	case "anthropic", "openai", "openai-compatible":
		return provider.ServeAllModels && !slices.Contains(provider.ModelBlocklist, modelID) &&
			ValidatePublicID(modelID) == nil && ValidatePublicID(instance+"/"+modelID) == nil
	default:
		return false
	}
}

// AllowsStackUnlistedModel applies the saved catalog's publisher-aware serving rules.
func (file File) AllowsStackUnlistedModel(instance string, publisher VertexPublisher, modelID string) bool {
	provider := file.Providers[instance]
	switch provider.Type {
	case "bedrock":
		return publisher == "" && provider.ServeAllModels && ValidBedrockTarget(modelID) &&
			ValidatePublicID(instance+"/"+modelID) == nil &&
			savedBedrockBlockIndex(provider.ModelBlocklist, modelID) < 0
	case "vertex":
		return provider.ServeAllModels && ValidateVertexTarget(publisher, modelID) == nil &&
			ValidatePublicID(instance+"/"+string(publisher)+"/"+modelID) == nil &&
			savedVertexBlockIndex(provider.ModelBlocklist, publisher, modelID) < 0
	default:
		return publisher == "" && file.AllowsUnlistedModel(instance, modelID)
	}
}

func savedBedrockBlockIndex(ids []string, modelID string) int {
	leaf := func(id string) string {
		if strings.HasPrefix(id, "arn:") {
			_, target, _ := strings.Cut(id, "/")
			return target
		}
		return id
	}
	target := leaf(modelID)
	return slices.IndexFunc(ids, func(id string) bool { return leaf(id) == target })
}

func savedVertexBlockIndex(ids []string, publisher VertexPublisher, modelID string) int {
	resolved := anthropic.ResolveVertexModelID(modelID)
	return slices.IndexFunc(ids, func(id string) bool {
		prefix, model, qualified := strings.Cut(id, "/")
		return qualified && VertexPublisher(prefix) == publisher && anthropic.ResolveVertexModelID(model) == resolved
	})
}

func (file File) validateServing(operator bool) error {
	prefix := "modelcatalog"
	if operator {
		prefix = "config"
	}
	for _, name := range slices.Sorted(maps.Keys(file.Providers)) {
		provider := file.Providers[name]
		if operator && provider.ServeAllModels {
			if ValidatePublicID(name) != nil || strings.Contains(name, "/") {
				return fmt.Errorf("config: providers.%s.serveAllModels requires a valid instance name without a slash", name)
			}
			if !validDiscoveryText(provider.ProviderName) {
				return fmt.Errorf("config: providers.%s.providerName is invalid or exceeds the discovery limit", name)
			}
		}
		ids := provider.ModelBlocklist
		if len(ids) > maxBlockedModelIDs {
			return fmt.Errorf("%s: providers.%s.modelBlocklist allows at most %d entries", prefix, name, maxBlockedModelIDs)
		}
		for index, id := range ids {
			if err := ValidatePublicID(id); err != nil {
				return fmt.Errorf("%s: %s: %w", prefix, blocklistPath(name, index), err)
			}
			if !operator && provider.Type == "bedrock" {
				if !ValidBedrockTarget(id) {
					return fmt.Errorf("%s: %s must be a Bedrock model or inference profile ID or ARN", prefix, blocklistPath(name, index))
				}
				if savedBedrockBlockIndex(ids[:index], id) >= 0 {
					return fmt.Errorf("%s: %s repeats an earlier entry", prefix, blocklistPath(name, index))
				}
				continue
			}
			if slices.Contains(ids[:index], id) {
				return fmt.Errorf("%s: %s repeats an earlier entry", prefix, blocklistPath(name, index))
			}
			if !operator && provider.Type == "vertex" {
				publisher, model, _ := strings.Cut(id, "/")
				if ValidateVertexTarget(VertexPublisher(publisher), model) != nil {
					return fmt.Errorf("%s: %s must be a supported Vertex publisher and model in publisher/model form", prefix, blocklistPath(name, index))
				}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(file.Models)) {
		model := file.Models[id]
		for index, candidate := range append([]Primary{model.Primary}, model.Fallback...) {
			provider := file.Providers[candidate.Provider]
			ids := provider.ModelBlocklist
			if len(ids) == 0 {
				continue
			}
			var blocked int
			if !operator && provider.Type == "bedrock" {
				blocked = savedBedrockBlockIndex(ids, candidate.Model)
			} else if !operator && provider.Type == "vertex" {
				blocked = savedVertexBlockIndex(ids, candidate.VertexPublisher(), candidate.Model)
			} else {
				blocked = slices.Index(ids, candidate.Model)
			}
			if blocked >= 0 {
				return fmt.Errorf("%s: %s conflicts with a listed target", prefix, blocklistPath(candidate.Provider, blocked))
			}
			if candidate.ServerFallbacks == nil {
				continue
			}
			path := fmt.Sprintf("models.%s.primary", id)
			if index > 0 {
				path = fmt.Sprintf("models.%s.fallback[%d]", id, index-1)
			}
			if candidate.ServerFallbacks.AllowDefault {
				return fmt.Errorf("%s: %s.serverFallbacks.allowDefault is incompatible with providers.%s.modelBlocklist", prefix, path, candidate.Provider)
			}
			for i, fallback := range candidate.ServerFallbacks.Models {
				if blocked := slices.Index(ids, fallback); blocked >= 0 {
					return fmt.Errorf("%s: %s.serverFallbacks.models[%d] conflicts with %s", prefix, path, i, blocklistPath(candidate.Provider, blocked))
				}
			}
		}
	}
	return nil
}

func blocklistPath(name string, index int) string {
	return fmt.Sprintf("providers.%s.modelBlocklist[%d]", name, index)
}

func validateServingYAML(providers *yaml.Node) error {
	if providers.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(providers.Content); i += 2 {
		name, provider := providers.Content[i].Value, providers.Content[i+1]
		if provider.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j < len(provider.Content); j += 2 {
			field, value := provider.Content[j].Value, provider.Content[j+1]
			switch field {
			case "serveAllModels":
				if value.Tag != "!!bool" {
					return fmt.Errorf("config: providers.%s.serveAllModels must be a boolean", name)
				}
			case "modelBlocklist":
				if value.Kind != yaml.SequenceNode {
					return fmt.Errorf("config: providers.%s.modelBlocklist must be a sequence", name)
				}
				for index, entry := range value.Content {
					if entry.Tag != "!!str" {
						return fmt.Errorf("config: %s must be a string", blocklistPath(name, index))
					}
				}
			}
		}
	}
	return nil
}
