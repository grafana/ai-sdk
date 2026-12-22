package config

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"

	"go.yaml.in/yaml/v4"
)

const (
	// MaxDiscoveryModelIDs bounds discovery IDs, including aliases.
	MaxDiscoveryModelIDs = 1024
	maxAliases           = 128
	maxStringBytes       = 2048
)

// MaxListedModelIDBytes is the inventory limit for a provider model ID.
const MaxListedModelIDBytes = 256

// MaxPublicIDBytes fits a qualified selector from the largest supported inventory ID.
const MaxPublicIDBytes = validation.DNS1123LabelMaxLength + len("/") + MaxListedModelIDBytes

var publicIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// File contains strict named provider and model configuration.
type File struct {
	Providers map[string]Provider `yaml:"providers"`
	Models    map[string]Model    `yaml:"models"`
}

// Provider configures one named provider instance.
type Provider struct {
	Type      string `yaml:"type"`
	APIKeyEnv string `yaml:"apiKeyEnv"`
	BaseURL   string `yaml:"baseURL,omitempty"`
	Region    string `yaml:"region,omitempty"`
	// ProviderName overrides the openai-compatible provider identifier.
	ProviderName string `yaml:"providerName,omitempty"`
	// SupportsStructuredOutputs enables JSON-schema response formats for an
	// openai-compatible provider.
	SupportsStructuredOutputs bool `yaml:"supportsStructuredOutputs,omitempty"`
	// UseMaxCompletionTokens sends the common output limit as max_completion_tokens.
	UseMaxCompletionTokens bool       `yaml:"useMaxCompletionTokens,omitempty"`
	Project                string     `yaml:"project,omitempty"`
	Location               string     `yaml:"location,omitempty"`
	Auth                   VertexAuth `yaml:"auth,omitempty"`
	ServiceAccountKeyEnv   *string    `yaml:"serviceAccountKeyEnv,omitempty"`
	ServeAllModels         bool       `yaml:"serveAllModels,omitempty"`
	ModelBlocklist         []string   `yaml:"modelBlocklist,omitempty"`
}

// Model configures one canonical public model and its aliases.
type Model struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description,omitempty"`
	Primary     Primary   `yaml:"primary"`
	Fallback    []Primary `yaml:"fallback,omitempty"`
	Aliases     []string  `yaml:"aliases,omitempty"`
}

// Primary maps one public model to a named provider and backend model ID.
type Primary struct {
	Provider   string           `yaml:"provider"`
	Model      string           `yaml:"model"`
	Deployment string           `yaml:"deployment,omitempty"`
	Publisher  *VertexPublisher `yaml:"publisher,omitempty"`
	// ServerFallbacks allows Anthropic server-side fallback for this
	// candidate. Without it, the candidate refuses server-side fallback.
	ServerFallbacks *ServerFallbacks `yaml:"serverFallbacks,omitempty"`
	// Skills lists the Anthropic container skills callers of this candidate
	// may request. Without it, the candidate refuses every skill.
	Skills *SkillsPolicy `yaml:"skills,omitempty"`
}

// DestinationModel returns the model name sent to the backend.
func (p Primary) DestinationModel() string {
	if p.Deployment != "" {
		return p.Deployment
	}
	return p.Model
}

// ServerFallbacks is the operator policy for Anthropic server-side fallback
// (providerOptions.anthropic.fallbacks) on one anthropic candidate. Models
// lists the fallback model IDs an explicit chain may name, compared exactly.
// AllowDefault admits "default", which lets Anthropic choose the model. Every
// candidate that names the same provider instance and backend model must carry
// an equal policy.
type ServerFallbacks struct {
	Models       []string `yaml:"models,omitempty"`
	AllowDefault bool     `yaml:"allowDefault,omitempty"`
}

// ResolvedProvider contains startup-resolved provider settings and credentials.
type ResolvedProvider struct {
	Type                      string
	APIKey                    string
	BaseURL                   string
	Region                    string
	ProviderName              string
	SupportsStructuredOutputs bool
	UseMaxCompletionTokens    bool
	Vertex                    *ResolvedVertex
}

// ParseModelCatalog validates exactly one bounded strict YAML model catalog
// document. Failures never include the document; a syntax error names only
// its line and column.
func ParseModelCatalog(document string) (File, error) {
	if len(document) > MaxModelCatalogBytes {
		return File{}, fmt.Errorf("config: %s exceeds %d bytes", SettingName(ModelCatalogSetting), MaxModelCatalogBytes)
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(document), &node); err != nil {
		return File{}, fmt.Errorf("config: invalid YAML document%s", yamlErrorPosition(err))
	}
	if err := validateDocumentShape(&node); err != nil {
		return File{}, err
	}
	if err := validateBedrockProviderFields(node.Content[0]); err != nil {
		return File{}, err
	}
	if err := validateFoundryProviderYAML(yamlField(node.Content[0], "providers")); err != nil {
		return File{}, err
	}
	if err := validateTargetYAML(node.Content[0]); err != nil {
		return File{}, err
	}
	decoder := yaml.NewDecoder(strings.NewReader(document))
	decoder.KnownFields(true)
	var result File
	if err := decoder.Decode(&result); err != nil {
		return File{}, fmt.Errorf("config: invalid YAML fields or values")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return File{}, fmt.Errorf("config: invalid trailing YAML document%s", yamlErrorPosition(err))
		}
		return File{}, fmt.Errorf("config: trailing YAML document is not allowed")
	}
	if err := result.Validate(); err != nil {
		return File{}, err
	}
	return result, nil
}

// Validate validates an operator catalog, including its credential references.
func (file File) Validate() error { return file.validate(true) }

// ValidateShape validates provider types and fields, provider references,
// model routes and their skills and server fallback policies, public IDs,
// aliases and discovery bounds, without requiring models or an apiKeyEnv
// reference.
func (file File) ValidateShape() error { return file.validate(false) }

func (file File) validate(operator bool) error {
	if len(file.Providers) == 0 {
		return fmt.Errorf("config: at least one provider is required")
	}
	var servesUnlisted bool
	for name, provider := range file.Providers {
		servesUnlisted = servesUnlisted || provider.ServeAllModels
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("config: provider name must not be empty")
		}
		if provider.Region != "" && provider.Type != "bedrock" && provider.Type != "bedrock-mantle" {
			return fmt.Errorf("config: providers.%s.region is only supported for bedrock or bedrock-mantle providers", name)
		}
		switch provider.Type {
		case "bedrock", "bedrock-mantle":
			if !operator && provider.Type == "bedrock-mantle" {
				return fmt.Errorf("config: providers.%s.type bedrock-mantle is only supported in the operator catalog", name)
			}
			if err := validateBedrockProvider(name, provider, operator); err != nil {
				return err
			}
			continue
		case AzureFoundryType:
			if err := validateFoundryProvider(name, provider, operator); err != nil {
				return err
			}
			continue
		case "anthropic", "openai":
			if provider.ProviderName != "" {
				return fmt.Errorf("config: providers.%s.providerName is only supported for openai-compatible providers", name)
			}
			if provider.SupportsStructuredOutputs {
				return fmt.Errorf("config: providers.%s.supportsStructuredOutputs is only supported for openai-compatible providers", name)
			}
			if provider.UseMaxCompletionTokens {
				return fmt.Errorf("config: providers.%s.useMaxCompletionTokens is only supported for openai-compatible providers", name)
			}
		case "openai-compatible":
			if provider.ProviderName != "" && strings.TrimSpace(provider.ProviderName) == "" {
				return fmt.Errorf("config: providers.%s.providerName must not be blank", name)
			}
			if strings.TrimSpace(provider.BaseURL) == "" {
				return fmt.Errorf("config: providers.%s.baseURL is required for openai-compatible providers", name)
			}
			// The provider name doubles as the provider-option namespace callers
			// use for this backend, and the host owns the call-level control
			// namespace. Naming a provider after it would leave that backend's
			// call options read as host controls.
			// The Gateway writes its defaults under the name before the first dot,
			// trimmed and in camelCase, so "gateway.chat", " gateway" and
			// "gateway-" collide too.
			if (execution.Target{ProviderName: provider.ProviderName}).CompatibleNamespace() == execution.ControlNamespace {
				return fmt.Errorf("config: providers.%s.providerName %q is reserved by the runtime as the host provider-option namespace; rename the provider", name, execution.ControlNamespace)
			}
		case "vertex":
			check := provider.validateVertexShape
			if operator {
				if provider.ServeAllModels {
					return fmt.Errorf("config: providers.%s.serveAllModels is not supported for Vertex; list model targets instead", name)
				}
				check = provider.validateVertex
			}
			if err := check(name); err != nil {
				return err
			}
			continue
		default:
			supported := "anthropic, bedrock, openai, openai-compatible or vertex"
			if operator {
				supported = "anthropic, azure-foundry, bedrock, bedrock-mantle, openai, openai-compatible or vertex"
			}
			return fmt.Errorf("config: providers.%s.type %q is unsupported (want %s)", name, provider.Type, supported)
		}
		if provider.Project != "" || provider.Location != "" || provider.Auth != "" || provider.ServiceAccountKeyEnv != nil {
			return fmt.Errorf("config: providers.%s sets Vertex fields on a non-Vertex provider", name)
		}
		if operator && strings.TrimSpace(provider.APIKeyEnv) == "" {
			return fmt.Errorf("config: providers.%s.apiKeyEnv is required", name)
		}
	}
	if operator && file.Models == nil {
		return fmt.Errorf("config: models must be a map")
	}
	if operator && len(file.Models) == 0 && !servesUnlisted {
		return fmt.Errorf("config: at least one model is required unless a provider sets serveAllModels")
	}
	rowCount := 0
	for _, model := range file.Models {
		if len(model.Aliases) > maxAliases || len(model.Fallback)+1 > MaxProviderAttempts || len(model.Aliases)+1 > MaxDiscoveryModelIDs-rowCount {
			return fmt.Errorf("config: configured discovery cardinality exceeds limit")
		}
		rowCount += len(model.Aliases) + 1
		if !validDiscoveryText(model.Name) || !validDiscoveryText(model.Description) || !validDiscoveryText(model.Primary.Provider) || !validDiscoveryText(model.Primary.Model) || !validDiscoveryText(file.Providers[model.Primary.Provider].ProviderName) {
			return fmt.Errorf("config: configured discovery text is invalid or exceeds limit")
		}
		for _, candidate := range model.Fallback {
			if !validDiscoveryText(candidate.Provider) || !validDiscoveryText(candidate.Model) || !validDiscoveryText(file.Providers[candidate.Provider].ProviderName) {
				return fmt.Errorf("config: configured candidate text is invalid or exceeds limit")
			}
		}
	}
	publicIDs := make(map[string]string, len(file.Models))
	for id, model := range file.Models {
		if err := ValidatePublicID(id); err != nil {
			return fmt.Errorf("config: model %q: %w", id, err)
		}
		if strings.TrimSpace(model.Name) == "" {
			return fmt.Errorf("config: models.%s.name is required", id)
		}
		if strings.TrimSpace(model.Primary.Provider) == "" {
			return fmt.Errorf("config: models.%s.primary.provider is required", id)
		}
		if _, ok := file.Providers[model.Primary.Provider]; !ok {
			return fmt.Errorf("config: models.%s.primary.provider references unknown provider %q", id, model.Primary.Provider)
		}
		if strings.TrimSpace(model.Primary.Model) == "" {
			return fmt.Errorf("config: models.%s.primary.model is required", id)
		}
		path := fmt.Sprintf("models.%s.primary", id)
		providerType := file.Providers[model.Primary.Provider].Type
		if err := validateBedrockTarget(path, providerType, model.Primary.Model); err != nil {
			return err
		}
		if err := validateTarget(path, providerType, model.Primary); err != nil {
			return err
		}
		if err := validateServerFallbacks(path, model.Primary.ServerFallbacks, providerType); err != nil {
			return err
		}
		if err := validateSkillsPolicy(path, model.Primary.Skills, providerType); err != nil {
			return err
		}
		seenCandidates := map[candidateKey]struct{}{keyOf(model.Primary): {}}
		for index, candidate := range model.Fallback {
			if strings.TrimSpace(candidate.Provider) == "" || strings.TrimSpace(candidate.Model) == "" {
				return fmt.Errorf("config: models.%s.fallback[%d] requires provider and model", id, index)
			}
			if _, ok := file.Providers[candidate.Provider]; !ok {
				return fmt.Errorf("config: models.%s.fallback[%d] references unknown provider", id, index)
			}
			if _, exists := seenCandidates[keyOf(candidate)]; exists {
				return fmt.Errorf("config: models.%s.fallback[%d] repeats a candidate", id, index)
			}
			seenCandidates[keyOf(candidate)] = struct{}{}
			path := fmt.Sprintf("models.%s.fallback[%d]", id, index)
			providerType := file.Providers[candidate.Provider].Type
			if err := validateBedrockTarget(path, providerType, candidate.Model); err != nil {
				return err
			}
			if err := validateTarget(path, providerType, candidate); err != nil {
				return err
			}
			if err := validateServerFallbacks(path, candidate.ServerFallbacks, providerType); err != nil {
				return err
			}
			if err := validateSkillsPolicy(path, candidate.Skills, providerType); err != nil {
				return err
			}
		}
		if existing, ok := publicIDs[id]; ok {
			return fmt.Errorf("config: public model ID %q collides with %s", id, existing)
		}
		publicIDs[id] = "canonical model"
	}
	if err := file.validatePoliciesPerDestination(); err != nil {
		return err
	}
	for id, model := range file.Models {
		seenAliases := make(map[string]struct{}, len(model.Aliases))
		for _, alias := range model.Aliases {
			if err := ValidatePublicID(alias); err != nil {
				return fmt.Errorf("config: model %q alias %q: %w", id, alias, err)
			}
			if _, exists := seenAliases[alias]; exists {
				return fmt.Errorf("config: model %q repeats alias %q", id, alias)
			}
			seenAliases[alias] = struct{}{}
			if existing, exists := publicIDs[alias]; exists {
				return fmt.Errorf("config: alias %q collides with %s", alias, existing)
			}
			publicIDs[alias] = "alias"
		}
	}
	return file.validateServing(operator)
}

// ResolveProviderSecrets resolves each unique referenced environment variable once.
func (file File) ResolveProviderSecrets(lookupEnv LookupEnv) (map[string]ResolvedProvider, error) {
	if lookupEnv == nil {
		return nil, fmt.Errorf("config: environment lookup is nil")
	}
	values := make(map[string]string)
	lookup := func(name string) string {
		value, exists := values[name]
		if !exists {
			if found, ok := lookupEnv(name); ok {
				value = found
			}
			values[name] = value
		}
		return value
	}
	resolved := make(map[string]ResolvedProvider, len(file.Providers))
	for name, provider := range file.Providers {
		switch provider.Type {
		case "bedrock", "bedrock-mantle":
			if err := validateBedrockProvider(name, provider, true); err != nil {
				return nil, err
			}
			resolved[name] = ResolvedProvider{Type: provider.Type, Region: provider.Region}
		case AzureFoundryType:
			account, err := resolveFoundryProvider(name, provider, lookup)
			if err != nil {
				return nil, err
			}
			resolved[name] = account
		case "anthropic", "openai", "openai-compatible":
			if strings.TrimSpace(provider.APIKeyEnv) == "" {
				return nil, fmt.Errorf("config: providers.%s.apiKeyEnv is required", name)
			}
			value := lookup(provider.APIKeyEnv)
			if value == "" {
				return nil, fmt.Errorf("config: providers.%s.apiKeyEnv %q is unset or empty", name, provider.APIKeyEnv)
			}
			resolved[name] = ResolvedProvider{
				Type:                      provider.Type,
				APIKey:                    value,
				BaseURL:                   provider.BaseURL,
				ProviderName:              provider.ProviderName,
				SupportsStructuredOutputs: provider.SupportsStructuredOutputs,
				UseMaxCompletionTokens:    provider.UseMaxCompletionTokens,
			}
		case "vertex":
			vertex, err := provider.resolveVertex(name, lookup)
			if err != nil {
				return nil, err
			}
			resolved[name] = ResolvedProvider{Type: provider.Type, Vertex: &vertex}
		default:
			return nil, fmt.Errorf("config: providers.%s.type is unsupported", name)
		}
	}
	return resolved, nil
}

// validateServerFallbacks validates the policy of the candidate at path. Its
// errors never contain policy values.
func validateServerFallbacks(path string, policy *ServerFallbacks, providerType string) error {
	if policy == nil {
		return nil
	}
	if providerType != "anthropic" {
		return fmt.Errorf("config: %s.serverFallbacks is only supported for anthropic providers", path)
	}
	if !policy.AllowDefault && len(policy.Models) == 0 {
		return fmt.Errorf("config: %s.serverFallbacks must allow default or at least one model", path)
	}
	seen := make(map[string]struct{}, len(policy.Models))
	for index, model := range policy.Models {
		if strings.TrimSpace(model) == "" {
			return fmt.Errorf("config: %s.serverFallbacks.models[%d] must not be empty", path, index)
		}
		if !validDiscoveryText(model) {
			return fmt.Errorf("config: %s.serverFallbacks.models[%d] is invalid or exceeds limit", path, index)
		}
		if _, exists := seen[model]; exists {
			return fmt.Errorf("config: %s.serverFallbacks.models[%d] repeats a model", path, index)
		}
		seen[model] = struct{}{}
	}
	return nil
}

// equalServerFallbacks compares validated policies, treating Models as a set.
// A nil policy equals only another nil policy.
func equalServerFallbacks(a, b *ServerFallbacks) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.AllowDefault == b.AllowDefault && sameStringSet(a.Models, b.Models)
}

// validatePoliciesPerDestination requires one skills policy and one
// server-side fallback policy per provider instance and backend model across
// routes, because request routing attempts a repeated destination once and
// would otherwise apply whichever placement came first.
func (file File) validatePoliciesPerDestination() error {
	type placement struct {
		path      string
		candidate Primary
	}
	ids := make([]string, 0, len(file.Models))
	for id := range file.Models {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	first := make(map[candidateKey]placement)
	for _, id := range ids {
		model := file.Models[id]
		candidates := append([]Primary{model.Primary}, model.Fallback...)
		for index, candidate := range candidates {
			path := fmt.Sprintf("models.%s.primary", id)
			if index > 0 {
				path = fmt.Sprintf("models.%s.fallback[%d]", id, index-1)
			}
			key := keyOf(candidate)
			existing, ok := first[key]
			if !ok {
				first[key] = placement{path: path, candidate: candidate}
				continue
			}
			if !equalSkillsPolicies(existing.candidate.Skills, candidate.Skills) {
				return fmt.Errorf("config: %s.skills differs from %s.skills for the same provider and model", path, existing.path)
			}
			if !equalServerFallbacks(existing.candidate.ServerFallbacks, candidate.ServerFallbacks) {
				return fmt.Errorf("config: %s.serverFallbacks differs from %s.serverFallbacks for the same provider and model", path, existing.path)
			}
		}
	}
	return nil
}

func validDiscoveryText(value string) bool {
	return len(value) <= maxStringBytes && utf8.ValidString(value)
}

// ValidatePublicID checks the public model ID or alias against the discovery contract.
func ValidatePublicID(value string) error {
	if len(value) < 1 || len(value) > MaxPublicIDBytes || !publicIDPattern.MatchString(value) {
		return fmt.Errorf("public ID must be 1-%d ASCII bytes matching %s", MaxPublicIDBytes, publicIDPattern.String())
	}
	return nil
}

// yamlErrorPosition returns " at line L, column C" for a YAML load error, or
// an empty string when err has no position. It reads only the position
// because the parser message can quote the document.
func yamlErrorPosition(err error) string {
	var loadErr *yaml.LoadError
	if !errors.As(err, &loadErr) || loadErr.Mark.Line == 0 {
		return ""
	}
	return " at " + loadErr.Mark.String()
}

func validateDocumentShape(document *yaml.Node) error {
	if err := rejectYAMLIndirection(document); err != nil {
		return err
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("config: YAML root must be a mapping")
	}
	root := document.Content[0]
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Kind != yaml.ScalarNode || root.Content[i].Tag != "!!str" {
			return fmt.Errorf("config: YAML root mapping keys must be strings")
		}
		if root.Content[i].Value == "providers" {
			if err := validateServingYAML(root.Content[i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectYAMLIndirection(node *yaml.Node) error {
	if node.Tag == "!!merge" || node.Kind == yaml.AliasNode {
		return fmt.Errorf("config: YAML merge keys and aliases are not supported")
	}
	for _, child := range node.Content {
		if err := rejectYAMLIndirection(child); err != nil {
			return err
		}
	}
	return nil
}
