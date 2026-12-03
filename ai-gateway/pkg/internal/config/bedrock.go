package config

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

var (
	bedrockRegionPattern   = regexp.MustCompile(`^(?:[a-z]{2}|eusc)(?:-[a-z0-9]+)+-[0-9]+$`)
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

func validateBedrockProvider(name string, provider Provider) error {
	if !ValidBedrockRegion(provider.Region) {
		return fmt.Errorf("config: providers.%s.region must be an explicit lowercase AWS region", name)
	}
	if provider.APIKeyEnv != "" || provider.BaseURL != "" || provider.ProviderName != "" || provider.SupportsStructuredOutputs || provider.UseMaxCompletionTokens ||
		provider.Project != "" || provider.Location != "" || provider.Auth != "" || provider.ServiceAccountKeyEnv != nil {
		return fmt.Errorf("config: providers.%s bedrock only accepts type and region", name)
	}
	return nil
}

func validateBedrockTarget(path, providerType, id string) error {
	if providerType != "bedrock" {
		return nil
	}
	if !ValidBedrockTarget(id) {
		return fmt.Errorf("config: %s.model must be a Bedrock model or inference profile ID or ARN", path)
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
		for j := 0; j+1 < len(fields.Content); j += 2 {
			if fields.Content[j].Value != "type" || fields.Content[j+1].Value != "bedrock" {
				continue
			}
			for k := 0; k+1 < len(fields.Content); k += 2 {
				switch fields.Content[k].Value {
				case "type", "region":
				default:
					return fmt.Errorf("config: bedrock providers only accept type and region")
				}
			}
		}
	}
	return nil
}
