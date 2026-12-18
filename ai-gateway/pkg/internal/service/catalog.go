package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativeoptions"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	openaicompatible "github.com/grafana/ai-sdk/providers/openai-compatible"
)

type modelConstructor func(config nativemodel.Config, modelID string, client *http.Client) provider.LanguageModel
type vertexConstructor func(instance string, account config.ResolvedVertex, publisher catalog.VertexPublisher, modelID string) (provider.LanguageModel, error)

// ModelFactory gives one lower model its logical identity, without changing it.
// The lower model may be a fallback chain. Logical observers are not applied
// here: the runtime applies them to the selection with [ModelObservers].
type ModelFactory func(canonicalID string, lower provider.LanguageModel) (provider.LanguageModel, error)

// Catalog is the configured model catalog. It also keeps each route's
// physical candidates, the same instances its prebuilt model uses, so a
// request's routing controls can compose them.
type Catalog struct {
	catalog.Catalog
	routes        map[string]physicalRoute
	factory       ModelFactory
	physical      *PhysicalAttemptSink
	unlisted      config.File
	accounts      map[string]config.ResolvedProvider
	keys          []string
	buildUnlisted func(config.Primary) (provider.LanguageModel, error)
}

// physicalRoute is one configured route's candidates in configured order.
type physicalRoute struct {
	descriptors []config.Primary
	candidates  []provider.LanguageModel
}

// BuildCatalog constructs every configured model exactly once.
func BuildCatalog(ctx context.Context, file config.File, providers map[string]config.ResolvedProvider, client *http.Client, factory ModelFactory, physical ...*PhysicalAttemptSink) (*Catalog, error) {
	vertex := func(_ string, account config.ResolvedVertex, publisher catalog.VertexPublisher, modelID string) (provider.LanguageModel, error) {
		return nativemodel.NewVertex(ctx, account, publisher, modelID, client)
	}
	return buildOperatorCatalog(file, providers, client, nativemodel.NewAnthropic, vertex, factory, physical...)
}

func buildCatalog(file config.File, providers map[string]config.ResolvedProvider, client *http.Client, construct modelConstructor, factory ModelFactory, physical ...*PhysicalAttemptSink) (*Catalog, error) {
	return buildOperatorCatalog(file, providers, client, construct, nil, factory, physical...)
}

func buildOperatorCatalog(file config.File, providers map[string]config.ResolvedProvider, client *http.Client, construct modelConstructor, vertex vertexConstructor, factory ModelFactory, physical ...*PhysicalAttemptSink) (*Catalog, error) {
	if factory == nil {
		return nil, fmt.Errorf("gateway service: model factory is required")
	}
	for name, configured := range file.Providers {
		if configured.ServeAllModels || configured.ModelBlocklist != nil {
			if isBedrockType(configured.Type) || isBedrockType(providers[name].Type) {
				return nil, fmt.Errorf("gateway service: provider %q cannot set operator serving policy for Bedrock", name)
			}
		}
	}
	var sink *PhysicalAttemptSink
	if len(physical) != 0 {
		sink = physical[0]
	}
	routes := make(map[string]physicalRoute, len(file.Models))
	ids := make([]string, 0, len(file.Models))
	for id := range file.Models {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	bedrockCredentials := make(map[string]aws.CredentialsProvider)
	entries := make([]catalog.StaticEntry, 0, len(ids))
	for _, id := range ids {
		configured := file.Models[id]
		descriptors := append([]config.Primary{configured.Primary}, configured.Fallback...)
		candidates := make([]provider.LanguageModel, 0, len(descriptors))
		configuredCandidates := make([]catalog.ConfiguredCandidate, 0, len(descriptors))
		for _, descriptor := range descriptors {
			providerConfig, ok := providers[descriptor.Provider]
			if !ok {
				return nil, fmt.Errorf("gateway service: model %q references unresolved provider", id)
			}
			if descriptor.ServerFallbacks != nil && providerConfig.Type != "anthropic" {
				return nil, fmt.Errorf("gateway service: model %q sets server fallbacks on a provider that is not anthropic", id)
			}
			var candidate provider.LanguageModel
			var identity catalog.ConfiguredCandidate
			var err error
			switch providerConfig.Type {
			case "bedrock", "bedrock-mantle":
				if !config.ValidBedrockRegion(providerConfig.Region) || descriptor.Publisher != nil {
					return nil, fmt.Errorf("gateway service: provider %q is invalid", descriptor.Provider)
				}
				chain := bedrockCredentials[descriptor.Provider]
				if chain == nil {
					chain = nativemodel.NewBedrockWorkload(providerConfig.Region)
					bedrockCredentials[descriptor.Provider] = chain
				}
				target := execution.Target{Type: execution.TargetBedrock, ModelID: descriptor.Model}
				var model provider.LanguageModel
				if providerConfig.Type == "bedrock-mantle" {
					target.Type = execution.TargetOpenAI
					model = nativeoptions.StatelessResponses(nativemodel.NewBedrockMantle(providerConfig.Region, descriptor.Model, client, chain))
				} else {
					model = nativemodel.NewBedrock(providerConfig.Region, descriptor.Model, client, chain)
				}
				candidate, identity = configuredCandidate(model, target, providerConfig.Type, descriptor.Provider)
				if providerConfig.Type == "bedrock-mantle" {
					identity.AttemptProvider = model.Provider()
				}
			case config.AzureFoundryType:
				candidate, identity, err = newFoundryCandidate(providerConfig, descriptor, client)
			case "vertex":
				candidate, identity, err = newVertexCandidate(providerConfig.Vertex, descriptor, vertex)
			default:
				candidate, identity, err = newCandidate(providerConfig, descriptor, anthropicPolicy(descriptor), client, construct, true)
			}
			if errors.Is(err, errNilCandidate) {
				return nil, fmt.Errorf("gateway service: constructing model %q returned nil", id)
			}
			if err != nil {
				return nil, err
			}
			configuredCandidates = append(configuredCandidates, identity)
			candidates = append(candidates, candidate)
		}
		lower, err := composeCandidates(candidates, descriptors, sink)
		if err != nil {
			return nil, err
		}
		routes[id] = physicalRoute{descriptors: descriptors, candidates: candidates}
		model, err := factory(id, lower)
		if err != nil {
			return nil, fmt.Errorf("gateway service: composing model %q: %w", id, err)
		}
		if model == nil {
			return nil, fmt.Errorf("gateway service: composing model %q returned nil", id)
		}
		entries = append(entries, catalog.StaticEntry{
			Info: catalog.ModelInfo{
				ID:          id,
				Name:        configured.Name,
				Description: configured.Description,
				Aliases:     append([]string(nil), configured.Aliases...),
				Candidates:  configuredCandidates,
			},
			Model: model,
		})
	}
	static, err := catalog.NewStatic(entries)
	if err != nil {
		return nil, err
	}
	c := &Catalog{Catalog: static, routes: routes, factory: factory, physical: sink}
	for name, configured := range file.Providers {
		if !configured.ServeAllModels {
			continue
		}
		account, ok := providers[name]
		if !ok || account.APIKey == "" {
			return nil, fmt.Errorf("gateway service: provider %q is unresolved", name)
		}
		if c.accounts == nil {
			c.accounts = make(map[string]config.ResolvedProvider)
			c.unlisted.Providers = make(map[string]config.Provider)
		}
		c.accounts[name] = account
		configured.ModelBlocklist = slices.Clone(configured.ModelBlocklist)
		c.unlisted.Providers[name] = configured
	}
	if len(c.accounts) != 0 {
		for _, account := range providers {
			c.keys = append(c.keys, account.APIKey)
		}
		c.buildUnlisted = func(descriptor config.Primary) (provider.LanguageModel, error) {
			candidate, _, err := newCandidate(c.accounts[descriptor.Provider], descriptor, nativeoptions.AnthropicPolicy{}, client, construct, true)
			return candidate, err
		}
	}
	return c, nil
}

func isBedrockType(providerType string) bool {
	return providerType == "bedrock" || providerType == "bedrock-mantle"
}

// IsListed reports whether id is a listed canonical ID.
func (c *Catalog) IsListed(id string) bool {
	_, listed := c.routes[id]
	return listed
}

// ResolveModel returns a prebuilt listed model or constructs one eligible unlisted candidate.
func (c *Catalog) ResolveModel(ctx context.Context, id string) (catalog.ResolvedModel, error) {
	listed, err := c.Catalog.ResolveModel(ctx, id)
	if !errors.Is(err, catalog.ErrUnknownModel) {
		return listed, err
	}
	group, err := unlistedGroup(c.unlisted, id)
	if err != nil {
		return catalog.ResolvedModel{}, err
	}
	lower, err := c.buildUnlisted(group.descriptors[0])
	if err != nil {
		return catalog.ResolvedModel{}, err
	}
	model, err := c.factory(id, lower)
	if err != nil {
		return catalog.ResolvedModel{}, err
	}
	if model == nil {
		return catalog.ResolvedModel{}, fmt.Errorf("gateway service: composing model %q returned nil", id)
	}
	return catalog.ResolvedModel{ID: id, Model: model, Candidates: group.candidates}, nil
}

var errNilCandidate = errors.New("gateway service: constructing a candidate returned nil")

func newFoundryCandidate(account config.ResolvedProvider, descriptor config.Primary, client *http.Client) (provider.LanguageModel, catalog.ConfiguredCandidate, error) {
	if descriptor.Publisher != nil || descriptor.Skills != nil || descriptor.ServerFallbacks != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: Foundry provider %q is invalid", descriptor.Provider)
	}
	model, err := nativemodel.NewFoundry(nativemodel.Config{APIKey: account.APIKey, BaseURL: account.BaseURL}, descriptor.Model, descriptor.Deployment, client)
	if err != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: constructing Foundry provider %q failed", descriptor.Provider)
	}
	guarded := nativeoptions.Model{LanguageModel: model, Validate: nativeoptions.Anthropic(nativeoptions.AnthropicPolicy{})}
	candidate, identity := configuredCandidate(guarded, execution.Target{Type: execution.TargetAnthropic, ModelID: descriptor.Model}, model.Provider(), descriptor.Provider)
	return candidate, identity, nil
}

func newVertexCandidate(account *config.ResolvedVertex, descriptor config.Primary, construct vertexConstructor) (provider.LanguageModel, catalog.ConfiguredCandidate, error) {
	authConfigured := account != nil &&
		(account.Auth == config.VertexServiceAccount && account.ServiceAccountKey != "" ||
			account.Auth == config.VertexDeploymentIdentity && account.ServiceAccountKey == "")
	if !authConfigured || construct == nil || descriptor.Skills != nil || descriptor.ServerFallbacks != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: Vertex provider %q is invalid", descriptor.Provider)
	}
	publisher := descriptor.VertexPublisher()
	if err := config.ValidateVertexTarget(publisher, descriptor.Model); err != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: Vertex provider %q: %w", descriptor.Provider, err)
	}
	candidate, err := construct(descriptor.Provider, *account, publisher, descriptor.Model)
	if err != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: constructing Vertex provider %q failed", descriptor.Provider)
	}
	if candidate == nil {
		return nil, catalog.ConfiguredCandidate{}, errNilCandidate
	}
	guarded := nativeoptions.Model{LanguageModel: vertexModel{LanguageModel: candidate}, Validate: nativeoptions.Vertex}
	model := execution.Translate(guarded, execution.Target{Type: execution.TargetAnthropic, ModelID: descriptor.Model})
	return model, catalog.ConfiguredCandidate{ProviderInstance: descriptor.Provider, Provider: "vertex", ModelID: descriptor.Model, Publisher: publisher}, nil
}

// newCandidate constructs the physical model of one configured candidate and
// returns it with its configured identity. An anthropic candidate validates
// its call options under policy.
func newCandidate(providerConfig config.ResolvedProvider, descriptor config.Primary, policy nativeoptions.AnthropicPolicy, client *http.Client, construct modelConstructor, operator bool) (provider.LanguageModel, catalog.ConfiguredCandidate, error) {
	if providerConfig.APIKey == "" || descriptor.Publisher != nil {
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: provider %q is invalid", descriptor.Provider)
	}
	var candidate provider.LanguageModel
	var validateOptions func(provider.CallOptions) error
	target := execution.Target{ModelID: descriptor.Model}
	switch providerConfig.Type {
	case "anthropic":
		candidate = construct(nativemodel.Config{APIKey: providerConfig.APIKey, BaseURL: providerConfig.BaseURL}, descriptor.Model, client)
		validateOptions = nativeoptions.Anthropic(policy)
		target.Type = execution.TargetAnthropic
	case "openai-compatible":
		if providerConfig.BaseURL == "" {
			return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: provider %q is invalid", descriptor.Provider)
		}
		options := []openaicompatible.Option{
			openaicompatible.WithAPIKey(providerConfig.APIKey),
			openaicompatible.WithBaseURL(providerConfig.BaseURL),
			openaicompatible.WithHTTPClient(client),
			openaicompatible.WithProviderName(providerConfig.ProviderName),
			openaicompatible.WithStructuredOutputs(providerConfig.SupportsStructuredOutputs),
			// ProviderWire finish parts carry usage, so streams must request it.
			openaicompatible.WithIncludeUsage(true),
		}
		if providerConfig.UseMaxCompletionTokens {
			options = append(options, openaicompatible.WithRequestTransform(useMaxCompletionTokens))
		}
		candidate = openaicompatible.New(descriptor.Model, options...)
		providerName := candidate.Provider()
		validateOptions = func(options provider.CallOptions) error {
			return nativeoptions.Compatible(options, providerName)
		}
		target.Type, target.ProviderName = execution.TargetOpenAICompatible, providerName
	case "openai":
		candidate = nativemodel.NewOpenAI(nativemodel.Config{APIKey: providerConfig.APIKey, BaseURL: providerConfig.BaseURL}, descriptor.Model, client)
		if operator {
			candidate = nativeoptions.StatelessResponses(candidate)
		}
		target.Type = execution.TargetOpenAI
	default:
		return nil, catalog.ConfiguredCandidate{}, fmt.Errorf("gateway service: provider %q is invalid", descriptor.Provider)
	}
	if candidate == nil {
		return nil, catalog.ConfiguredCandidate{}, errNilCandidate
	}
	if validateOptions != nil {
		candidate = nativeoptions.Model{LanguageModel: candidate, Validate: validateOptions}
	}
	candidate, identity := configuredCandidate(candidate, target, providerSlug(providerConfig.Type, providerConfig.ProviderName), descriptor.Provider)
	return candidate, identity, nil
}

func configuredCandidate(model provider.LanguageModel, target execution.Target, slug, instance string) (provider.LanguageModel, catalog.ConfiguredCandidate) {
	identity := catalog.ConfiguredCandidate{ProviderInstance: instance, Provider: slug, ModelID: target.ModelID}
	return execution.Translate(model, target), identity
}

func useMaxCompletionTokens(body map[string]any) (map[string]any, error) {
	if limit, ok := body["max_tokens"]; ok {
		if _, explicit := body["max_completion_tokens"]; !explicit {
			body["max_completion_tokens"] = limit
		}
		delete(body, "max_tokens")
	}
	return body, nil
}

// providerSlug returns a configured provider's slug in discovery and routing:
// an openai-compatible provider's providerName when set, otherwise its type.
func providerSlug(providerType, providerName string) string {
	if providerType == "openai-compatible" && providerName != "" {
		return providerName
	}
	return providerType
}

// composeCandidates returns the only candidate, or an ordered fallback chain
// over candidates whose physical attempts are recorded against descriptors.
func composeCandidates(candidates []provider.LanguageModel, descriptors []config.Primary, sink *PhysicalAttemptSink) (provider.LanguageModel, error) {
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	ordered, err := fallback.New(candidates...)
	if err != nil {
		return nil, err
	}
	return ordered.WithDecider(execution.FallbackDecider).WithAttemptObserver(physicalAttemptObserver(descriptors, sink)), nil
}

// ConfiguredIdentity is the [ModelFactory] of configured models: provider
// `grafana` and the canonical public model ID.
func ConfiguredIdentity(canonicalID string, lower provider.LanguageModel) (provider.LanguageModel, error) {
	if lower == nil {
		return nil, fmt.Errorf("lower model is nil")
	}
	return middleware.Wrap(middleware.WrapOptions{
		Model:      lower,
		ProviderID: "grafana",
		ModelID:    canonicalID,
	}), nil
}

// anthropicPolicy converts a configured candidate's skills and server-side
// fallback policies. Configured candidates never admit container IDs, and an
// absent policy refuses every skill or every active server-side fallback.
func anthropicPolicy(descriptor config.Primary) nativeoptions.AnthropicPolicy {
	var policy nativeoptions.AnthropicPolicy
	if fallbacks := descriptor.ServerFallbacks; fallbacks != nil {
		policy.Fallbacks = nativeoptions.NewAnthropicFallbackPolicy(fallbacks.Models, fallbacks.AllowDefault)
	}
	if skills := descriptor.Skills; skills != nil {
		grants := make([]nativeoptions.AnthropicSkillGrant, 0, len(skills.Allow))
		for _, entry := range skills.Allow {
			grants = append(grants, nativeoptions.AnthropicSkillGrant{Type: anthropic.ContainerSkillType(entry.Type), SkillID: entry.SkillID, Versions: entry.Versions})
		}
		policy.Skills = nativeoptions.AllowlistedAnthropicSkills(grants)
	}
	return policy
}
