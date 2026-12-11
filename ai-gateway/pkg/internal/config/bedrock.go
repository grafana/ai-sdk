package config

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

var (
	bedrockRegionPattern   = regexp.MustCompile(`^(?:[a-z]{2}|eusc)(?:-[a-z0-9]+)+-[0-9]+$`)
	mantleIDPattern        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*\.[A-Za-z0-9][A-Za-z0-9._-]*$`)
	bedrockIDPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
	bedrockModelARNPattern = regexp.MustCompile(`^arn:aws(?:-[a-z0-9-]+)?:bedrock:[a-z0-9-]+:(?:[0-9]{12})?:(?:foundation-model|inference-profile|application-inference-profile)/[A-Za-z0-9][A-Za-z0-9._:-]*$`)
)

// ValidBedrockRegion reports whether region can be used as a regional AWS DNS label.
func ValidBedrockRegion(region string) bool {
	return len(region) <= 63 && bedrockRegionPattern.MatchString(region)
}

// ValidBedrockTarget reports whether id is a supported Bedrock model or profile spelling.
func ValidBedrockTarget(id string) bool {
	if strings.HasPrefix(id, "arn:") {
		return bedrockModelARNPattern.MatchString(id)
	}
	return bedrockIDPattern.MatchString(id)
}

func validateBedrockProvider(name string, provider Provider, operator bool) error {
	if !ValidBedrockRegion(provider.Region) {
		return fmt.Errorf("config: providers.%s.region must be an explicit lowercase AWS region", name)
	}
	if provider.APIKeyEnv != "" || provider.BaseURL != "" || provider.ProviderName != "" || provider.SupportsStructuredOutputs || provider.UseMaxCompletionTokens ||
		(operator && (provider.ServeAllModels || provider.ModelBlocklist != nil)) ||
		provider.Project != "" || provider.Location != "" || provider.Auth != "" || provider.ServiceAccountKeyEnv != nil {
		return fmt.Errorf("config: providers.%s %s only accepts type and region", name, provider.Type)
	}
	return nil
}

func validateBedrockTarget(path, providerType, id string) error {
	switch providerType {
	case "bedrock":
		if !ValidBedrockTarget(id) {
			return fmt.Errorf("config: %s.model must be a Bedrock model or inference profile ID or ARN", path)
		}
	case "bedrock-mantle":
		prefix, _, _ := strings.Cut(id, ".")
		switch prefix {
		case "global", "us", "eu", "apac", "au", "ca", "in", "jp":
			return fmt.Errorf("config: %s.model must not be a Converse inference profile ID", path)
		}
		if !mantleIDPattern.MatchString(id) {
			return fmt.Errorf("config: %s.model must be a bare vendor-qualified Mantle model ID", path)
		}
	}
	return nil
}

func validateBedrockProviderFields(root *yaml.Node) error {
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "providers" {
			return validateBedrockEntries(root.Content[i+1])
		}
	}
	return nil
}

func validateBedrockEntries(providers *yaml.Node) error {
	if providers.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(providers.Content); i += 2 {
		fields := providers.Content[i+1]
		if fields.Kind != yaml.MappingNode {
			continue
		}
		var discriminator struct {
			Type string `yaml:"type"`
		}
		if err := fields.Decode(&discriminator); err != nil || (discriminator.Type != "bedrock" && discriminator.Type != "bedrock-mantle") {
			continue
		}
		for j := 0; j+1 < len(fields.Content); j += 2 {
			key := fields.Content[j]
			if key.Tag != "!!str" || (key.Value != "type" && key.Value != "region") {
				return fmt.Errorf("config: %s providers only accept type and region", discriminator.Type)
			}
		}
	}
	return nil
}
