package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"go.yaml.in/yaml/v4"
	"k8s.io/apimachinery/pkg/util/validation"
)

// VertexAuth selects the credential source for an operator Vertex instance.
type VertexAuth string

const (
	// VertexServiceAccount uses only the explicit key secret.
	VertexServiceAccount VertexAuth = "service-account"
	// VertexDeploymentIdentity uses Google Application Default Credentials.
	VertexDeploymentIdentity VertexAuth = "deployment-identity"
)

// VertexPublisher identifies a publisher on a Vertex target.
type VertexPublisher = catalog.VertexPublisher

// VertexPublisherAnthropic is the supported Vertex publisher.
const VertexPublisherAnthropic = catalog.VertexPublisherAnthropic

// VertexTokenEndpoint is Google's OAuth token endpoint for Vertex service-account keys.
const VertexTokenEndpoint = "https://oauth2.googleapis.com/token"

var (
	vertexProjectPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	vertexModelPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]*$`)
	vertexSecretEnv      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ResolvedVertex contains the credential settings of an operator Vertex instance.
type ResolvedVertex struct {
	Auth              VertexAuth
	Project           string
	Location          string
	ServiceAccountKey string `json:"-"`
	PrivateKey        string `json:"-"`
}

func (p Provider) validateVertexShape(name string) error {
	path := "providers." + name
	if !vertexProjectPattern.MatchString(p.Project) || len(p.Project) > MaxListedModelIDBytes {
		return fmt.Errorf("config: %s.project must be a non-empty Vertex project path segment", path)
	}
	if len(validation.IsDNS1123Label(p.Location)) != 0 {
		return fmt.Errorf("config: %s.location must be a single DNS label", path)
	}
	if p.APIKeyEnv != "" || p.BaseURL != "" || p.ProviderName != "" || p.SupportsStructuredOutputs {
		return fmt.Errorf("config: %s does not support apiKeyEnv, baseURL, providerName or supportsStructuredOutputs for Vertex", path)
	}
	if p.UseMaxCompletionTokens {
		return fmt.Errorf("config: %s.useMaxCompletionTokens is only supported for openai-compatible providers", path)
	}
	return nil
}

func (p Provider) validateVertex(name string) error {
	if err := p.validateVertexShape(name); err != nil {
		return err
	}
	path := "providers." + name
	switch p.Auth {
	case VertexServiceAccount:
		if p.ServiceAccountKeyEnv == nil || !vertexSecretEnv.MatchString(*p.ServiceAccountKeyEnv) {
			return fmt.Errorf("config: %s.serviceAccountKeyEnv must name an environment variable for service-account auth", path)
		}
	case VertexDeploymentIdentity:
		if p.ServiceAccountKeyEnv != nil {
			return fmt.Errorf("config: %s.serviceAccountKeyEnv cannot be used with deployment-identity auth", path)
		}
	default:
		return fmt.Errorf("config: %s.auth must be service-account or deployment-identity", path)
	}
	return nil
}

// ValidateVertexPublisher admits the supported exact publisher discriminator.
func ValidateVertexPublisher(publisher VertexPublisher) error {
	if publisher != VertexPublisherAnthropic {
		return fmt.Errorf("publisher must be anthropic for Vertex")
	}
	return nil
}

// ValidateVertexTarget validates the publisher and bare model ID of a configured Vertex target.
func ValidateVertexTarget(publisher VertexPublisher, modelID string) error {
	if err := ValidateVertexPublisher(publisher); err != nil {
		return err
	}
	if len(modelID) > MaxListedModelIDBytes || !vertexModelPattern.MatchString(modelID) {
		return fmt.Errorf("model must be a Vertex model path segment")
	}
	return nil
}

func validateTarget(path, providerType string, target Primary) error {
	if providerType == "vertex" {
		if err := ValidateVertexTarget(target.VertexPublisher(), target.Model); err != nil {
			return fmt.Errorf("config: %s.%w", path, err)
		}
	} else if target.Publisher != nil {
		return fmt.Errorf("config: %s.publisher is only supported for Vertex", path)
	}
	return validateFoundryTarget(path, providerType, target)
}

// VertexPublisher returns the target's publisher, or an empty discriminator if omitted.
func (p Primary) VertexPublisher() VertexPublisher {
	if p.Publisher != nil {
		return *p.Publisher
	}
	return ""
}

func validateTargetYAML(root *yaml.Node) error {
	check := func(node *yaml.Node, path string) error {
		if publisher := yamlField(node, "publisher"); publisher != nil && publisher.Tag != "!!str" {
			return fmt.Errorf("config: %s.publisher must be a string", path)
		}
		if deployment := yamlField(node, "deployment"); deployment != nil && (deployment.Tag != "!!str" || deployment.Value == "") {
			return fmt.Errorf("config: %s.deployment must be a non-empty string", path)
		}
		return nil
	}
	models := yamlField(root, "models")
	if models == nil || models.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(models.Content); i += 2 {
		name, model := models.Content[i].Value, models.Content[i+1]
		if err := check(yamlField(model, "primary"), "models."+name+".primary"); err != nil {
			return err
		}
		if fallback := yamlField(model, "fallback"); fallback != nil && fallback.Kind == yaml.SequenceNode {
			for j, candidate := range fallback.Content {
				if err := check(candidate, fmt.Sprintf("models.%s.fallback[%d]", name, j)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func yamlField(node *yaml.Node, key string) *yaml.Node {
	if node != nil && node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return node.Content[i+1]
			}
		}
	}
	return nil
}

func (p Provider) resolveVertex(name string, lookup func(string) string) (ResolvedVertex, error) {
	if err := p.validateVertex(name); err != nil {
		return ResolvedVertex{}, err
	}
	resolved := ResolvedVertex{Auth: p.Auth, Project: p.Project, Location: p.Location}
	if p.Auth == VertexDeploymentIdentity {
		return resolved, nil
	}
	value := lookup(*p.ServiceAccountKeyEnv)
	if strings.TrimSpace(value) == "" || len(value) > MaxModelCatalogBytes {
		return ResolvedVertex{}, fmt.Errorf("config: providers.%s.serviceAccountKeyEnv must resolve to a non-empty bounded service-account key", name)
	}
	var doc struct {
		TokenURI   json.RawMessage `json:"token_uri"`
		PrivateKey string          `json:"private_key"`
	}
	if err := json.Unmarshal([]byte(value), &doc); err != nil {
		return ResolvedVertex{}, fmt.Errorf("config: providers.%s.serviceAccountKeyEnv must contain service-account JSON", name)
	}
	if len(doc.TokenURI) != 0 {
		var endpoint string
		if err := json.Unmarshal(doc.TokenURI, &endpoint); err != nil || endpoint != VertexTokenEndpoint {
			return ResolvedVertex{}, fmt.Errorf("config: providers.%s.serviceAccountKeyEnv must use the Google OAuth token endpoint", name)
		}
	}
	resolved.ServiceAccountKey = value
	resolved.PrivateKey = doc.PrivateKey
	return resolved, nil
}
