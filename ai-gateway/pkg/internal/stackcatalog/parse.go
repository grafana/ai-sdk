package stackcatalog

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

const (
	providerAnthropic  = "anthropic"
	providerBedrock    = "bedrock"
	providerOpenAI     = "openai"
	providerCompatible = "openai-compatible"
	providerVertex     = "vertex"
)

// Catalog is a checked stack catalog without provider keys.
type Catalog struct {
	config.File
	serving map[string]servingPolicy
}

// Parse validates a stack catalog spec whose providers have the secure keys
// in keys. A baseURL equal to its type's native endpoint counts as unset;
// any other must match one of endpoints, without a DNS lookup.
func Parse(spec v1alpha1.Spec, keys []string, endpoints outbound.CustomEndpoints) (Catalog, error) {
	if err := checkPolicy(spec); err != nil {
		return Catalog{}, err
	}
	file := convert(spec)
	if err := file.ValidateShape(); err != nil {
		return Catalog{}, err
	}
	if spec.Models == nil {
		return Catalog{}, fmt.Errorf("modelcatalog: spec.models must be a map")
	}
	serving, err := parseServingPolicies(spec, file)
	if err != nil {
		return Catalog{}, err
	}
	if err := checkEndpoints(file, endpoints); err != nil {
		return Catalog{}, err
	}
	if err := checkKeys(file, keys); err != nil {
		return Catalog{}, err
	}
	return Catalog{File: file, serving: serving}, nil
}

func checkPolicy(spec v1alpha1.Spec) error {
	for _, name := range slices.Sorted(maps.Keys(spec.Providers)) {
		if !validName(name) {
			return fmt.Errorf("modelcatalog: provider names must be DNS labels: 1 to 63 lowercase letters, digits or '-', starting and ending with a letter or digit")
		}
		provider := spec.Providers[name]
		switch provider.Type {
		case providerAnthropic, providerBedrock, providerOpenAI, providerCompatible, providerVertex:
		default:
			return fmt.Errorf("modelcatalog: providers.%s.type must be %s, %s, %s, %s or %s", name, providerAnthropic, providerBedrock, providerOpenAI, providerCompatible, providerVertex)
		}
		prefix := "providers." + name
		if provider.Type != providerBedrock && provider.Region != nil {
			return fmt.Errorf("modelcatalog: %s.region is only supported for bedrock providers", prefix)
		}
		if provider.Publisher != nil {
			return fmt.Errorf("modelcatalog: %s.publisher belongs on the model target", prefix)
		}
		for _, field := range []struct {
			name  string
			value *string
		}{
			{"auth", provider.Auth},
			{"apiKeyEnv", provider.ApiKeyEnv},
			{"serviceAccountKeyEnv", provider.ServiceAccountKeyEnv},
			{"tokenURI", provider.TokenURI},
			{"token_uri", provider.TokenUri},
			{"credentialFile", provider.CredentialFile},
			{"quotaProject", provider.QuotaProject},
		} {
			if deref(field.value) != "" {
				return fmt.Errorf("modelcatalog: %s.%s is not supported in saved catalogs", prefix, field.name)
			}
		}
		if provider.Type == providerVertex {
			switch {
			case provider.BaseURL != nil:
				return fmt.Errorf("modelcatalog: %s.baseURL is not supported for Vertex", prefix)
			case provider.ProviderName != nil:
				return fmt.Errorf("modelcatalog: %s.providerName is not supported for Vertex", prefix)
			case provider.SupportsStructuredOutputs != nil:
				return fmt.Errorf("modelcatalog: %s.supportsStructuredOutputs is not supported for Vertex", prefix)
			case provider.UseMaxCompletionTokens != nil:
				return fmt.Errorf("modelcatalog: %s.useMaxCompletionTokens is not supported for Vertex", prefix)
			}
		} else if provider.Project != nil || provider.Location != nil {
			return fmt.Errorf("modelcatalog: %s.project and %s.location are only supported for Vertex", prefix, prefix)
		}
		if provider.Type == providerBedrock {
			if err := checkBedrockFields(name, provider); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkBedrockFields(name string, provider v1alpha1.Provider) error {
	switch {
	case provider.BaseURL != nil:
		return fmt.Errorf("modelcatalog: providers.%s.baseURL is not supported for bedrock providers", name)
	case provider.ProviderName != nil:
		return fmt.Errorf("modelcatalog: providers.%s.providerName is not supported for bedrock providers", name)
	case provider.SupportsStructuredOutputs != nil:
		return fmt.Errorf("modelcatalog: providers.%s.supportsStructuredOutputs is not supported for bedrock providers", name)
	case provider.UseMaxCompletionTokens != nil:
		return fmt.Errorf("modelcatalog: providers.%s.useMaxCompletionTokens is not supported for bedrock providers", name)
	case deref(provider.ServeAllModels):
		return fmt.Errorf("modelcatalog: providers.%s.serveAllModels is not supported for bedrock providers", name)
	case len(provider.ModelBlocklist) != 0:
		return fmt.Errorf("modelcatalog: providers.%s.modelBlocklist is not supported for bedrock providers", name)
	}
	return nil
}

// checkEndpoints checks and normalizes each custom endpoint. Messages name
// the field path, never the URL or its host.
func checkEndpoints(file config.File, endpoints outbound.CustomEndpoints) error {
	for _, name := range slices.Sorted(maps.Keys(file.Providers)) {
		provider := file.Providers[name]
		if provider.BaseURL == "" {
			continue
		}
		endpoint, err := endpoints.Check(provider.BaseURL, nativemodel.DefaultBaseURL(provider.Type))
		switch {
		case errors.Is(err, outbound.ErrEndpointForm):
			return fmt.Errorf("modelcatalog: providers.%s.baseURL must be an absolute URL without userinfo, query, fragment, dot segments or encoded separators", name)
		case err != nil:
			return fmt.Errorf("modelcatalog: providers.%s.baseURL is not a listed custom endpoint", name)
		}
		provider.BaseURL = endpoint
		file.Providers[name] = provider
	}
	return nil
}

func convert(spec v1alpha1.Spec) config.File {
	file := config.File{Providers: make(map[string]config.Provider, len(spec.Providers)), Models: make(map[string]config.Model, len(spec.Models))}
	for name, provider := range spec.Providers {
		file.Providers[name] = config.Provider{
			Type:                      provider.Type,
			Region:                    deref(provider.Region),
			BaseURL:                   deref(provider.BaseURL),
			ProviderName:              deref(provider.ProviderName),
			SupportsStructuredOutputs: deref(provider.SupportsStructuredOutputs),
			UseMaxCompletionTokens:    deref(provider.UseMaxCompletionTokens),
			Project:                   deref(provider.Project),
			Location:                  deref(provider.Location),
		}
	}
	for id, model := range spec.Models {
		converted := config.Model{Name: model.Name, Primary: target(model.Primary), Aliases: slices.Clone(model.Aliases)}
		if model.Description != nil {
			converted.Description = *model.Description
		}
		for _, candidate := range model.Fallback {
			converted.Fallback = append(converted.Fallback, target(candidate))
		}
		file.Models[id] = converted
	}
	return file
}

func deref[T any](pointer *T) T {
	if pointer == nil {
		var zero T
		return zero
	}
	return *pointer
}

func target(value v1alpha1.Target) config.Primary {
	target := config.Primary{Provider: value.Provider, Model: value.Model}
	if value.Publisher != nil {
		target.Publisher = new(config.VertexPublisher(*value.Publisher))
	}
	if skills := value.Skills; skills != nil {
		allow := make([]config.AllowedSkill, len(skills.Allow))
		for i, entry := range skills.Allow {
			allow[i] = config.AllowedSkill{Type: config.SkillType(entry.Type), SkillID: entry.SkillId, Versions: slices.Clone(entry.Versions)}
		}
		target.Skills = &config.SkillsPolicy{Allow: allow}
	}
	if fallbacks := value.ServerFallbacks; fallbacks != nil {
		target.ServerFallbacks = &config.ServerFallbacks{Models: slices.Clone(fallbacks.Models), AllowDefault: deref(fallbacks.AllowDefault)}
	}
	return target
}

func checkKeys(file config.File, keys []string) error {
	for _, name := range slices.Sorted(maps.Keys(file.Providers)) {
		if !slices.Contains(keys, name) {
			return fmt.Errorf("modelcatalog: providers.%s requires the secure value secure.%s", name, name)
		}
	}
	for _, key := range slices.Sorted(slices.Values(keys)) {
		if _, ok := file.Providers[key]; !ok {
			return fmt.Errorf("modelcatalog: %s matches no provider", securePath(key))
		}
	}
	return nil
}

func validName(name string) bool { return len(validation.IsDNS1123Label(name)) == 0 }

// securePath names a secure key in errors. Keys that are not provider names
// are not echoed.
func securePath(key string) string {
	if validName(key) {
		return "secure." + key
	}
	return "a secure key that is not a provider name"
}
