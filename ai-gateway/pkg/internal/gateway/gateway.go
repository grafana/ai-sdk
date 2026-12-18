// Package gateway composes the Gateway plugin: settings, catalog, BYOK,
// telemetry, caller access and the protocol route handlers.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/simple"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"

	anthropicmessages "github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	"github.com/grafana/ai-sdk/ai-gateway/openai/responses"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension/tenanttype"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/discovery"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/extensionhost"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	modelcatalogv1alpha1 "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/service"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/stackcatalog"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/tenantconfig"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/provider"
)

// PluginID is the plugin ID declared in src/plugin.json. The host addresses
// delegated tokens to it, so every build must identify as it.
const PluginID = "grafana-aigateway-app"

// finalFlushBudget bounds the telemetry flush after the plugin host stops the plugin.
const finalFlushBudget = time.Second

// insecureSkipAuthenticationEnabled is the value with which the plugin host
// enables pluginauth.EnvVarInsecureSkipAuthentication.
const insecureSkipAuthenticationEnabled = "true"

// Options supplies the plugin host environment, process-wide sinks and the
// distribution's extensions.
type Options struct {
	LookupEnv  config.LookupEnv
	Logger     *slog.Logger
	Registerer prometheus.Registerer
	// Extensions are the distribution's extension definitions.
	Extensions []extension.Definition
	// Mandatory names the operator extensions that must be configured and
	// enabled.
	Mandatory []string
	// TenantTypes are the public tenant types the manifest declares. Every
	// tenant-scope extension must bind to one of them.
	TenantTypes []tenanttype.Type
}

// Gateway is the constructed plugin. An idle Gateway has no handler,
// authenticator or sinks.
type Gateway struct {
	handler       http.Handler
	authenticator authn.Authenticator
	sinks         sinks
	definitions   []extension.Definition
	logger        *slog.Logger
	endpoints     outbound.CustomEndpoints
	stopProviders context.CancelFunc
	// access is decided once, when the first app is built.
	access     sync.Once
	apiAccess  bool
	connectErr error
}

// New validates settings and constructs every Gateway dependency before any
// request can be served. Configuration is validated before any secret is
// read, and failures are secret-safe.
//
// Without platform signing keys, New returns an idle Gateway without reading
// any other setting: hosts that never delegate requests to the plugin, such
// as a Grafana that routes the Gateway API elsewhere, need no Gateway
// configuration, and the plugin host rejects every request. Extension
// definitions are validated first, so an invalid build fails on every host.
func New(options Options) (*Gateway, error) {
	if err := extensionhost.ValidateDefinitions(options.Extensions, options.Mandatory, options.TenantTypes); err != nil {
		return nil, err
	}
	lookupEnv := options.LookupEnv
	keys, err := gatewayauth.SigningKeys(lookupEnv)
	if errors.Is(err, gatewayauth.ErrNoSigningKeys) {
		return newIdle(lookupEnv, options.Extensions)
	}
	if err != nil {
		return nil, err
	}
	settings, err := config.ParseSettings(lookupEnv)
	if err != nil {
		return nil, err
	}
	authenticator, err := gatewayauth.NewPlatformAuthenticator(gatewayauth.PlatformConfig{PluginID: PluginID, Group: manifestdata.LocalManifest().ManifestData.Group, Keys: keys})
	if err != nil {
		return nil, err
	}
	// The Agent Observability SDK reads the process environment itself.
	if err := settings.AgentObservability.ValidateAmbientEnvironment(os.LookupEnv); err != nil {
		return nil, err
	}
	entries, err := config.ParseExtensions(settings.Extensions)
	if err != nil {
		return nil, err
	}
	plan, err := extensionhost.NewPlan(options.Extensions, options.Mandatory, entries)
	if err != nil {
		return nil, err
	}
	file, providers, err := operatorCatalog(settings, lookupEnv)
	if err != nil {
		return nil, err
	}
	agentSecret, err := settings.AgentObservability.ResolveAuthSecret(lookupEnv)
	if err != nil {
		return nil, err
	}
	if err := plan.ResolveSecrets(lookupEnv); err != nil {
		return nil, err
	}
	keyIssuer := newCodingAgentIssuer(settings.Access.Mode, lookupEnv, options.Logger)
	sinks, err := newSinks(settings, options, agentSecret, plan, keyIssuer)
	if err != nil {
		return nil, err
	}
	providerLifetime, stopProviders := context.WithCancel(context.Background())
	keysHandler := newCodingAgentKeys(keyIssuer, options.Logger)
	handler, err := newRouteHandler(providerLifetime, settings, file, providers, append(configuredSecrets(providers, agentSecret), plan.Secrets()...), sinks, options.Logger, keysHandler)
	if err != nil {
		stopProviders()
		sinks.close(options.Logger)
		return nil, err
	}
	return &Gateway{handler: handler, authenticator: authenticator, sinks: sinks, definitions: options.Extensions, logger: options.Logger, endpoints: settings.Endpoints, stopProviders: stopProviders}, nil
}

// operatorCatalog parses and validates the operator catalog and resolves its
// provider keys. Without a catalog setting it returns an empty catalog and
// reads no key.
func operatorCatalog(settings config.Settings, lookupEnv config.LookupEnv) (config.File, map[string]config.ResolvedProvider, error) {
	if !settings.HasModelCatalog() {
		return config.File{}, nil, nil
	}
	file, err := config.ParseModelCatalog(settings.ModelCatalog)
	if err != nil {
		return config.File{}, nil, err
	}
	if err := validateProviderEndpoints(file); err != nil {
		return config.File{}, nil, err
	}
	providers, err := file.ResolveProviderSecrets(lookupEnv)
	if err != nil {
		return config.File{}, nil, err
	}
	if err := validateUnreferencedVertexKeys(file, providers); err != nil {
		return config.File{}, nil, err
	}
	return file, providers, nil
}

func validateProviderEndpoints(file config.File) error {
	for name, provider := range file.Providers {
		if provider.BaseURL == "" {
			continue
		}
		parsed, err := outbound.ValidateEndpoint(provider.BaseURL)
		if err != nil {
			return fmt.Errorf("gateway: validating provider %q endpoint: %w", name, err)
		}
		endpoint := parsed.String()
		if err := nativemodel.ValidateEndpointScheme(provider.Type, endpoint); err != nil {
			return fmt.Errorf("gateway: providers.%s.baseURL %w", name, err)
		}
		provider.BaseURL = endpoint
		file.Providers[name] = provider
	}
	return nil
}

// configuredSecrets lists the provider keys and exporter credential that
// Gateway-produced error summaries must not echo.
func configuredSecrets(providers map[string]config.ResolvedProvider, agentSecret string) []string {
	secrets := make([]string, 0, len(providers)+1)
	for _, provider := range providers {
		secrets = append(secrets, provider.APIKey)
		if vertex := provider.Vertex; vertex != nil && vertex.Auth == config.VertexServiceAccount {
			secrets = append(secrets, vertex.ServiceAccountKey, vertex.PrivateKey)
		}
	}
	if agentSecret != "" {
		secrets = append(secrets, agentSecret)
	}
	return secrets
}

// sinks are the telemetry destinations and extension instances that must be
// flushed and closed on shutdown.
type sinks struct {
	telemetry  *service.Telemetry
	agent      *service.AgentObservabilityRuntime
	attempts   *service.PhysicalAttemptSink
	extensions *extensionhost.Host
	customer   *customertelemetry.OTLPDelivery
}

func newSinks(settings config.Settings, options Options, agentSecret string, plan *extensionhost.Plan, keyIssuer codingagentkeys.Issuer) (sinks, error) {
	telemetry, err := service.NewTelemetry(options.Logger, service.TelemetryOptions{Registerer: options.Registerer})
	if err != nil {
		return sinks{}, err
	}
	agent, err := service.NewAgentObservabilityRuntime(settings.AgentObservability, agentSecret, telemetry)
	if err != nil {
		return sinks{}, err
	}
	extensions, err := extensionhost.New(extensionhost.Config{
		Plan:         plan,
		Logger:       options.Logger,
		Registerer:   telemetry.Registerer(),
		Clock:        time.Now,
		RequestInfo:  service.ExtensionRequest,
		DrainTimeout: execution.DefaultLimits.StreamDrainDuration,
	})
	if err != nil {
		return sinks{}, err
	}
	return sinks{
		telemetry: telemetry, agent: agent, attempts: service.NewPhysicalAttemptSink(options.Logger, telemetry),
		extensions: extensions, customer: newCustomerTelemetry(settings.Access.Mode, options.LookupEnv, options.Logger, telemetry.ObserveCustomerOmission, keyIssuer),
	}, nil
}

// close flushes the sinks and closes the extensions concurrently for at most
// the final flush budget.
func (s sinks) close(logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), finalFlushBudget)
	defer cancel()
	var closing sync.WaitGroup
	closing.Go(func() { s.attempts.Close(ctx) })
	closing.Go(func() { s.agent.Close(ctx) })
	closing.Go(func() { s.extensions.Close(ctx) })
	if s.customer != nil {
		closing.Go(func() { reportCustomerClose(logger, s.customer.Close(ctx)) })
	}
	closing.Wait()
}

func newRouteHandler(providerLifetime context.Context, settings config.Settings, file config.File, providers map[string]config.ResolvedProvider, secrets []string, sinks sinks, logger *slog.Logger, keysHandler http.Handler) (http.Handler, error) {
	nativeClient, err := outbound.NewModelClient(config.ProviderResponseHeaderTimeout, config.ProviderResponseBytes)
	if err != nil {
		return nil, err
	}
	catalog, err := service.BuildCatalog(providerLifetime, file, providers, nativeClient, service.ConfiguredIdentity, sinks.attempts)
	if err != nil {
		return nil, err
	}
	observers, err := service.NewModelObservers(sinks.telemetry, logger, sinks.agent, sinks.customer, execution.DefaultLimits.StreamDrainDuration, catalog.IsListed)
	if err != nil {
		return nil, err
	}
	var byokOptions *service.BYOKOptions
	if settings.Access.Mode == gatewayauth.AccessModeCloud {
		byokOptions = &service.BYOKOptions{Client: nativeClient, Endpoints: settings.Endpoints, Factory: service.BYOKIdentity}
	}
	runtime, err := execution.New(execution.Config{
		Selector:           service.NewSelector(catalog, byokOptions, &service.StackCatalogOptions{Client: nativeClient, Endpoints: settings.Endpoints}),
		Compose:            composeModel(sinks.extensions, observers),
		Limits:             execution.DefaultLimits,
		ConfiguredAPIKeys:  secrets,
		RequestBudget:      settings.InferenceRequestBudget,
		ObserveTermination: sinks.telemetry.ObserveInferenceTermination,
	})
	if err != nil {
		return nil, err
	}
	language, err := providerv4.New(runtime)
	if err != nil {
		return nil, err
	}
	chat, err := chatcompletions.New(runtime)
	if err != nil {
		return nil, err
	}
	responseOptions := []responses.Option{responses.WithUnsupportedFeature(sinks.telemetry.ObserveUnsupportedFeature)}
	if settings.ReasoningSealKey != "" {
		responseOptions = append(responseOptions, responses.WithReasoningSealKey([]byte(settings.ReasoningSealKey)))
	}
	openAIResponses, err := responses.New(runtime, responseOptions...)
	if err != nil {
		return nil, err
	}
	messages, err := anthropicmessages.New(runtime)
	if err != nil {
		return nil, err
	}
	probeTransport := outbound.NewProbeTransport(config.ProviderResponseHeaderTimeout)
	listings := service.NewCatalogHealthChecker(probeTransport, settings.Endpoints)
	stackLister := service.NewStackCatalogLister(probeTransport, settings.Endpoints)
	discoveryHandler := discovery.New(catalog.DiscoveryLister(probeTransport), stackLister, providerv4.DiscoveryProjection{}, providerv4.NewHostErrorWriter())
	anthropicModels, err := anthropicmessages.NewModels(stackLister)
	if err != nil {
		return nil, err
	}
	routes := productionRoutes(discoveryHandler, language, chat, messages, openAIResponses, catalogHealth(listings), catalogAvailableModels(listings), anthropicModels)
	return newHandler(settings.Access, sinks.telemetry, append(routes, codingAgentKeyRoutes(keysHandler)...))
}

// composeModel composes each call's model: the logical observers outside the
// extension pipeline, which is outside the selected model.
func composeModel(extensions *extensionhost.Host, observers *service.ModelObservers) execution.ModelComposer {
	return func(selected execution.Selection) (provider.LanguageModel, error) {
		selected.Model = inferenceModel{LanguageModel: selected.Model}
		model, err := extensions.Compose(selected)
		if err != nil {
			return nil, err
		}
		selected.Model = model
		return observers.Compose(selected)
	}
}

type inferenceModel struct {
	provider.LanguageModel
}

func (m inferenceModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	return m.LanguageModel.DoGenerate(outbound.WithUnaryRequest(ctx), options)
}

// newIdle returns the idle Gateway. It refuses to start when unverified
// requests are requested instead, since the plugin host would then serve them.
func newIdle(lookupEnv config.LookupEnv, definitions []extension.Definition) (*Gateway, error) {
	if skip, _ := lookupEnv(pluginauth.EnvVarInsecureSkipAuthentication); skip == insecureSkipAuthenticationEnabled {
		return nil, fmt.Errorf("config: set %s or %s to verify platform tokens; %s is not supported", pluginauth.EnvVarGrafanaJWKSURL, pluginauth.EnvVarGrafanaJWKS, pluginauth.EnvVarInsecureSkipAuthentication)
	}
	return &Gateway{definitions: definitions}, nil
}

// Idle reports whether the Gateway started without platform signing keys.
// An idle Gateway serves no requests.
func (g *Gateway) Idle() bool { return g.authenticator == nil }

// Handler returns the protocol route handler for the plugin route
// adapter, or nil when the Gateway is idle.
func (g *Gateway) Handler() http.Handler { return g.handler }

// Authenticator returns the plugin authenticator for delegated access tokens,
// or nil when the Gateway is idle.
func (g *Gateway) Authenticator() authn.Authenticator { return g.authenticator }

// Provider returns the app-sdk provider whose app serves Handler and the
// manifest kinds with their admission validators. The host's API access
// configuration reaches the app here, and the first app built decides it for
// the process: a running Gateway reads namespace tenant configuration through
// it, and without it applies tenant extension defaults and refuses Middleware
// writes.
func (g *Gateway) Provider() app.Provider {
	return simple.NewAppProvider(manifestdata.LocalManifest(), nil, func(cfg app.Config) (app.App, error) {
		g.access.Do(func() {
			g.apiAccess = cfg.KubeConfig.Host != ""
			if !g.Idle() {
				g.connectErr = g.connectTenants(cfg.KubeConfig, g.apiAccess)
			}
		})
		if g.connectErr != nil {
			return nil, g.connectErr
		}
		return simple.NewApp(simple.AppConfig{Name: cfg.ManifestData.AppName, KubeConfig: cfg.KubeConfig, Handler: g.handler, ManagedKinds: managedKinds(g.definitions, g.apiAccess, g.endpoints)})
	})
}

// connectTenants logs whether the plugin has API access and, when the build
// registers a tenant extension, connects namespace tenant configuration
// through it, or logs once that tenant configuration is not applied.
func (g *Gateway) connectTenants(kubeConfig rest.Config, apiAccess bool) error {
	g.logger.Info("gateway plugin API access", "available", apiAccess)
	if !slices.ContainsFunc(g.definitions, func(definition extension.Definition) bool { return definition.Scope == extension.ScopeTenant }) {
		return nil
	}
	if !apiAccess {
		g.logger.Warn("gateway tenant configuration is not applied: the plugin has no API access, so tenant extensions run with their defaults")
		return nil
	}
	reader, err := tenantconfig.NewReader(kubeConfig, g.logger)
	if err != nil {
		return err
	}
	g.sinks.extensions.ConnectTenants(reader)
	return nil
}

// managedKinds lists every manifest kind with its admission validator. The
// ModelCatalog validator checks custom endpoints against endpoints. The
// Middleware kind keeps specs raw for its validator, which accepts the tenant
// extensions among definitions; without API access, a validator that refuses
// every write replaces it. No kind has a reconciler or watcher, so the app
// starts no informers.
func managedKinds(definitions []extension.Definition, apiAccess bool, endpoints outbound.CustomEndpoints) []simple.AppManagedKind {
	var middleware simple.KindValidator = tenantconfig.NewValidator(definitions)
	if !apiAccess {
		middleware = tenantconfig.WithoutAPIAccess{}
	}
	return []simple.AppManagedKind{
		{Kind: modelcatalogv1alpha1.Kind(), Validator: stackcatalog.Validator{Endpoints: endpoints}},
		{Kind: tenantconfig.Kind(), Validator: middleware},
	}
}

// Close flushes Agent Observability and attempt records concurrently for at
// most the final flush budget, then releases them. Later records are dropped
// and counted. Closing an idle Gateway does nothing.
func (g *Gateway) Close() {
	if g.Idle() {
		return
	}
	g.stopProviders()
	g.sinks.close(g.logger)
}
