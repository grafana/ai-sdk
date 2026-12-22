package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/stackcatalog"
	"github.com/grafana/ai-sdk/provider"
)

// StackCatalog is one stored stack catalog as a request supplies it.
type StackCatalog struct {
	// Name is the catalog's object name.
	Name string
	// ResourceVersion is the verified route parent's revision, if supplied.
	ResourceVersion string
	// Spec is the stored spec, checked again on every selection.
	Spec v1alpha1.Spec
	// Keys are the catalog's decrypted secure values. Each key is a provider
	// name.
	Keys resource.DecryptedSecureValues
}

type stackCatalogKey struct{}

// WithStackCatalog returns ctx carrying the stack catalog a catalog route
// serves.
func WithStackCatalog(ctx context.Context, stack StackCatalog) context.Context {
	return context.WithValue(ctx, stackCatalogKey{}, stack)
}

// StackCatalogFromContext returns the stack catalog a catalog route serves.
func StackCatalogFromContext(ctx context.Context) (StackCatalog, bool) {
	stack, ok := ctx.Value(stackCatalogKey{}).(StackCatalog)
	return stack, ok
}

// StackCatalogOptions configures stack-catalog selection.
type StackCatalogOptions struct {
	// Client is the shared model HTTP client.
	Client *http.Client
	// Endpoints are the custom endpoints a catalog may use.
	Endpoints outbound.CustomEndpoints
}

// candidateBuilder constructs the physical model of one catalog candidate.
type candidateBuilder func(providerConfig config.ResolvedProvider, descriptor config.Primary, savedCredentials aws.Credentials) (provider.LanguageModel, error)

// SelectStackCatalog selects modelID from one stack catalog for one request.
// It refuses BYOK and any other unsupported gateway control, checks the stored
// catalog, failing with [execution.ErrCatalogConfiguration] without its
// reason, resolves the requested model and models entries within the catalog,
// and composes the routed chain. Only the chain's candidates are constructed,
// with the catalog's keys, and no physical attempt records are written. The
// selection carries the catalog's name and keys.
func SelectStackCatalog(ctx context.Context, stack StackCatalog, modelID string, gateway json.RawMessage, options StackCatalogOptions) (execution.Selection, error) {
	if options.Client == nil {
		return execution.Selection{}, fmt.Errorf("gateway service: model HTTP client is required")
	}
	return selectStackCatalog(stack, modelID, gateway, options.Endpoints, func(providerConfig config.ResolvedProvider, descriptor config.Primary, savedCredentials aws.Credentials) (provider.LanguageModel, error) {
		if providerConfig.Type == "bedrock" {
			chain := credentials.StaticCredentialsProvider{Value: savedCredentials}
			model := nativemodel.NewBedrock(providerConfig.Region, descriptor.Model, options.Client, chain)
			candidate, _ := configuredCandidate(model, execution.Target{Type: execution.TargetBedrock, ModelID: descriptor.Model}, providerConfig.Type, descriptor.Provider)
			return candidate, nil
		}
		if providerConfig.Type == "vertex" {
			construct := func(_ string, account config.ResolvedVertex, publisher catalog.VertexPublisher, modelID string) (provider.LanguageModel, error) {
				return nativemodel.NewVertex(ctx, account, publisher, modelID, options.Client)
			}
			model, _, err := newVertexCandidate(providerConfig.Vertex, descriptor, construct)
			if err != nil {
				return nil, execution.ErrCatalogConfiguration
			}
			return model, nil
		}
		candidate, _, err := newCandidate(providerConfig, descriptor, anthropicPolicy(descriptor), options.Client, nativemodel.NewAnthropic, false)
		return candidate, err
	})
}

func selectStackCatalog(stack StackCatalog, modelID string, gateway json.RawMessage, endpoints outbound.CustomEndpoints, build candidateBuilder) (execution.Selection, error) {
	controls, err := routing.Decode(gateway, routing.ConfiguredAccess)
	if err != nil {
		return execution.Selection{}, err
	}
	file, keys, err := parseStackCatalog(stack, endpoints)
	if err != nil {
		return execution.Selection{}, err
	}
	index := newStackIndex(file.File)
	groups, err := resolveGroups(modelID, controls.Models, index.resolve)
	if err != nil {
		return execution.Selection{}, err
	}
	completeRedactions := true
	for name, configured := range file.Providers {
		if configured.Type == "vertex" {
			fields, complete := stackcatalog.VertexCredentialRedactions(string(stack.Keys[name]))
			keys = append(keys, fields...)
			completeRedactions = completeRedactions && complete
		}
	}
	lower, expected, err := composeRoute(groups, controls, func(group routedGroup, candidate int) (provider.LanguageModel, error) {
		descriptor := group.descriptors[candidate]
		configured := file.Providers[descriptor.Provider]
		resolved := resolveStackProvider(configured, stack, descriptor.Provider)
		if configured.Type == "vertex" {
			account, _, err := stackcatalog.ResolveVertex(configured, string(stack.Keys[descriptor.Provider]))
			if err != nil {
				return nil, execution.ErrCatalogConfiguration
			}
			resolved.Vertex = &account
		}
		return build(resolved, descriptor, file.bedrock[descriptor.Provider])
	}, nil)
	if err != nil {
		return execution.Selection{}, err
	}
	model, err := ConfiguredIdentity(groups[0].canonical, lower)
	if err != nil {
		return execution.Selection{}, err
	}
	selected := execution.StackCatalogSelection(groups[0].canonical, stack.Name, model, expected, keys)
	if !completeRedactions {
		selected = selected.WithoutCustomerCatalogIdentifiers()
	}
	return selected, nil
}

type checkedStackCatalog struct {
	config.File
	bedrock map[string]aws.Credentials
}

// parseStackCatalog checks a stack catalog with the keys that have values, and
// returns it with those values. Any failure is [execution.ErrCatalogConfiguration],
// without the reason, which names spec identifiers.
func parseStackCatalog(stack StackCatalog, endpoints outbound.CustomEndpoints) (checkedStackCatalog, []string, error) {
	secureKeys := make([]string, 0, len(stack.Keys))
	keys := make([]string, 0, len(stack.Keys))
	for name, value := range stack.Keys {
		if value.IsZero() {
			continue
		}
		secureKeys = append(secureKeys, name)
		keys = append(keys, string(value))
	}
	file, err := stackcatalog.Parse(stack.Spec, secureKeys, endpoints)
	if err != nil {
		return checkedStackCatalog{}, nil, execution.ErrCatalogConfiguration
	}
	checked := checkedStackCatalog{File: file}
	for name, provider := range file.Providers {
		if provider.Type != "bedrock" {
			continue
		}
		credential, err := stackcatalog.ParseBedrockCredentials(stack.Keys[name])
		if err != nil {
			return checkedStackCatalog{}, nil, execution.ErrCatalogConfiguration
		}
		if checked.bedrock == nil {
			checked.bedrock = make(map[string]aws.Credentials)
		}
		checked.bedrock[name] = credential
		keys = append(keys, credential.AccessKeyID, credential.SecretAccessKey)
		if credential.SessionToken != "" {
			keys = append(keys, credential.SessionToken)
		}
	}
	return checked, keys, nil
}

func resolveStackProvider(configured config.Provider, stack StackCatalog, name string) config.ResolvedProvider {
	if configured.Type == "bedrock" {
		return config.ResolvedProvider{Type: configured.Type, Region: configured.Region}
	}
	if configured.Type == "vertex" {
		return config.ResolvedProvider{Type: configured.Type}
	}
	return config.ResolvedProvider{
		Type:                      configured.Type,
		APIKey:                    string(stack.Keys[name]),
		BaseURL:                   configured.BaseURL,
		ProviderName:              configured.ProviderName,
		SupportsStructuredOutputs: configured.SupportsStructuredOutputs,
		UseMaxCompletionTokens:    configured.UseMaxCompletionTokens,
	}
}

var errNoStackCatalog = errors.New("gateway service: the request carries no stack catalog")

// StackCatalogLister lists the models of the stack catalog a catalog route
// serves, checked like a selection, without constructing any model.
type StackCatalogLister struct {
	// Endpoints are the custom endpoints a catalog may use.
	Endpoints outbound.CustomEndpoints
	listings  *catalogDiscoveryListings
}

// NewStackCatalogLister creates a lister with its own provider inventory admission and cache.
func NewStackCatalogLister(transport http.RoundTripper, endpoints outbound.CustomEndpoints) StackCatalogLister {
	return StackCatalogLister{
		Endpoints: endpoints,
		listings:  newCatalogDiscoveryListings(transport),
	}
}

// ListModels implements [catalog.ModelLister]. A catalog that fails its checks
// fails with [execution.ErrCatalogConfiguration].
func (lister StackCatalogLister) ListModels(ctx context.Context) ([]catalog.ModelInfo, error) {
	stack, ok := StackCatalogFromContext(ctx)
	if !ok {
		return nil, errNoStackCatalog
	}
	file, keys, err := parseStackCatalog(stack, lister.Endpoints)
	if err != nil {
		return nil, err
	}
	infos := make([]catalog.ModelInfo, 0, len(file.Models))
	for _, id := range slices.Sorted(maps.Keys(file.Models)) {
		model := file.Models[id]
		group := listedStackGroup(file.File, id, id)
		infos = append(infos, catalog.ModelInfo{ID: id, Name: model.Name, Description: model.Description, Aliases: slices.Clone(model.Aliases), Candidates: group.candidates})
	}
	if caller, verified := gatewayauth.CallerFromContext(ctx); verified && lister.listings != nil {
		key := discoveryInventoryKey{catalog: healthCatalogID{caller.Namespace, stack.Name}, revision: stack.ResourceVersion}
		infos = lister.listings.appendUnlistedModels(ctx, key, file.File, keys, func(name string) config.ResolvedProvider {
			return resolveStackProvider(file.Providers[name], stack, name)
		}, infos, &savedCatalogDiscovery{stack: stack, checked: file})
	}
	return infos, nil
}

// stackIndex resolves a checked stack catalog's public IDs without
// constructing any model.
type stackIndex struct {
	file      config.File
	canonical map[string]string
}

func newStackIndex(file config.File) stackIndex {
	canonical := make(map[string]string, len(file.Models))
	for id, model := range file.Models {
		canonical[id] = id
		for _, alias := range model.Aliases {
			canonical[alias] = id
		}
	}
	return stackIndex{file: file, canonical: canonical}
}

func (index stackIndex) resolve(name string) (routedGroup, error) {
	id, listed := index.canonical[name]
	if listed {
		return listedStackGroup(index.file, name, id), nil
	}
	instance, suffix, qualified := strings.Cut(name, "/")
	if !qualified {
		return routedGroup{}, &catalog.UnknownModelError{ModelID: name}
	}
	model := suffix
	var publisher config.VertexPublisher
	if index.file.Providers[instance].Type == "vertex" {
		prefix, id, ok := strings.Cut(suffix, "/")
		if !ok {
			return routedGroup{}, &catalog.UnknownModelError{ModelID: name}
		}
		publisher, model = config.VertexPublisher(prefix), id
	}
	candidate, allowed := savedUnlistedCandidate(index.file, instance, publisher, model)
	if !allowed {
		return routedGroup{}, &catalog.UnknownModelError{ModelID: name}
	}
	descriptor := config.Primary{Provider: instance, Model: model}
	if publisher != "" {
		descriptor.Publisher = new(publisher)
	}
	return routedGroup{
		name: name, canonical: name,
		descriptors: []config.Primary{descriptor},
		candidates:  []catalog.ConfiguredCandidate{candidate},
	}, nil
}

func savedUnlistedCandidate(file config.File, instance string, publisher config.VertexPublisher, model string) (catalog.ConfiguredCandidate, bool) {
	if !file.AllowsStackUnlistedModel(instance, publisher, model) {
		return catalog.ConfiguredCandidate{}, false
	}
	configured := file.Providers[instance]
	return catalog.ConfiguredCandidate{
		ProviderInstance: instance, Provider: providerSlug(configured.Type, configured.ProviderName),
		ModelID: model, Publisher: publisher,
	}, true
}

func listedStackGroup(file config.File, name, id string) routedGroup {
	model := file.Models[id]
	descriptors := append([]config.Primary{model.Primary}, model.Fallback...)
	candidates := make([]catalog.ConfiguredCandidate, len(descriptors))
	for i, descriptor := range descriptors {
		configured := file.Providers[descriptor.Provider]
		candidates[i] = catalog.ConfiguredCandidate{
			ProviderInstance: descriptor.Provider, Provider: providerSlug(configured.Type, configured.ProviderName),
			ModelID: descriptor.Model, Publisher: descriptor.VertexPublisher(),
		}
	}
	return routedGroup{name: name, canonical: id, candidates: candidates, descriptors: descriptors, listedStackModel: true}
}
