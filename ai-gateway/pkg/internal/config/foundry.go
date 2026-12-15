package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/providers/azure/foundry"
	"go.yaml.in/yaml/v4"
	"golang.org/x/net/http/httpguts"
	"k8s.io/apimachinery/pkg/util/validation"
)

// AzureFoundryType is the operator provider type for Claude on Microsoft Foundry.
const AzureFoundryType = "azure-foundry"

var (
	foundryKeyEnvPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	foundryModelPattern      = regexp.MustCompile(`^claude-[a-z0-9]+(?:-[a-z0-9]+)*$`)
	foundryDeploymentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func validateFoundryProvider(name string, p Provider, operator bool) error {
	path := "providers." + name
	if !operator {
		return fmt.Errorf("config: %s.type is only supported in the operator catalog", path)
	}
	if p.Region != "" || p.ProviderName != "" || p.SupportsStructuredOutputs || p.UseMaxCompletionTokens || p.ServeAllModels || p.ModelBlocklist != nil ||
		p.Project != "" || p.Location != "" || p.Auth != "" || p.ServiceAccountKeyEnv != nil {
		return fmt.Errorf("config: %s azure-foundry only accepts type, baseURL and apiKeyEnv", path)
	}
	parsed, err := outbound.ValidateEndpoint(p.BaseURL)
	if err != nil || parsed.Scheme != "https" || strings.Contains(p.BaseURL, "#") {
		return fmt.Errorf("config: %s.baseURL must be an explicit HTTPS Foundry endpoint without userinfo, query or fragment", path)
	}
	if !validFoundryHost(parsed) {
		return fmt.Errorf("config: %s.baseURL must name a concrete host", path)
	}
	if strings.HasSuffix(parsed.Host, ":") {
		return fmt.Errorf("config: %s.baseURL has an invalid port", path)
	}
	if port := parsed.Port(); port != "" {
		if value, err := strconv.ParseUint(port, 10, 16); err != nil || value == 0 {
			return fmt.Errorf("config: %s.baseURL has an invalid port", path)
		}
	}
	if _, err := foundry.NormalizeBaseURL(p.BaseURL); err != nil {
		return fmt.Errorf("config: %s.baseURL must be a Foundry resource host or its /anthropic root", path)
	}
	if !foundryKeyEnvPattern.MatchString(p.APIKeyEnv) {
		return fmt.Errorf("config: %s.apiKeyEnv must name an environment variable", path)
	}
	return nil
}

func validFoundryHost(endpoint *url.URL) bool {
	host := endpoint.Hostname()
	if strings.HasPrefix(endpoint.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6() && addr.Zone() == ""
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if len(host) > validation.DNS1123SubdomainMaxLength {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(validation.IsDNS1123Label(label)) != 0 {
			return false
		}
	}
	return true
}

func resolveFoundryProvider(name string, p Provider, lookup func(string) string) (ResolvedProvider, error) {
	if err := validateFoundryProvider(name, p, true); err != nil {
		return ResolvedProvider{}, err
	}
	key := strings.TrimSpace(lookup(p.APIKeyEnv))
	if key == "" || !httpguts.ValidHeaderFieldValue(key) {
		return ResolvedProvider{}, fmt.Errorf("config: providers.%s.apiKeyEnv must resolve to a non-empty valid API key header value", name)
	}
	return ResolvedProvider{Type: p.Type, APIKey: key, BaseURL: p.BaseURL}, nil
}

func validateFoundryTarget(path, providerType string, target Primary) error {
	if providerType != AzureFoundryType {
		if target.Deployment != "" {
			return fmt.Errorf("config: %s.deployment is only supported for azure-foundry providers", path)
		}
		return nil
	}
	if len(target.Model) > MaxListedModelIDBytes || !foundryModelPattern.MatchString(target.Model) {
		return fmt.Errorf("config: %s.model must be a bare canonical Claude model ID", path)
	}
	if len(target.Deployment) > MaxListedModelIDBytes || !foundryDeploymentPattern.MatchString(target.Deployment) {
		return fmt.Errorf("config: %s.deployment must be a bare Foundry deployment name", path)
	}
	return nil
}

func validateFoundryProviderYAML(providers *yaml.Node) error {
	if providers == nil || providers.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(providers.Content); i += 2 {
		name, fields := providers.Content[i].Value, providers.Content[i+1]
		if kind := yamlField(fields, "type"); kind == nil || kind.Value != AzureFoundryType {
			continue
		}
		for j := 0; j < len(fields.Content); j += 2 {
			switch key := fields.Content[j].Value; key {
			case "type", "baseURL", "apiKeyEnv":
				if fields.Content[j+1].Tag != "!!str" {
					return fmt.Errorf("config: providers.%s.%s must be a string", name, key)
				}
			default:
				return fmt.Errorf("config: providers.%s azure-foundry only accepts type, baseURL and apiKeyEnv", name)
			}
		}
	}
	return nil
}
