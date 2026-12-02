package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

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

func validateVertexModel(path, providerType, modelID string) error {
	if providerType == "vertex" && !ValidVertexModelID(modelID) {
		return fmt.Errorf("config: %s.model must be a Vertex model path segment", path)
	}
	return nil
}

// ValidVertexModelID reports whether the ID fits one Vertex model path segment.
func ValidVertexModelID(modelID string) bool {
	return len(modelID) <= MaxListedModelIDBytes && vertexModelPattern.MatchString(modelID)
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
		TokenURI json.RawMessage `json:"token_uri"`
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
	return resolved, nil
}
