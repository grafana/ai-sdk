package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
)

// LookupEnv resolves one environment variable.
type LookupEnv func(string) (string, bool)

// AgentObservabilityProtocol selects the generation export transport.
type AgentObservabilityProtocol string

const (
	AgentObservabilityGRPC AgentObservabilityProtocol = "grpc"
	AgentObservabilityHTTP AgentObservabilityProtocol = "http"
)

// SettingEnvironmentPrefix prefixes every plugin setting. Grafana passes each
// key of its [plugin.grafana-aigateway-app] configuration section to the
// plugin as GF_PLUGIN_<KEY>.
const SettingEnvironmentPrefix = "GF_PLUGIN_"

const (
	// MaxModelCatalogBytes bounds the model catalog setting. It stays well
	// below the 128 KiB a single environment variable can hold on Linux.
	MaxModelCatalogBytes = 64 << 10
	// MaxExtensionsBytes bounds the operator extension setting, for the same
	// reason.
	MaxExtensionsBytes = 64 << 10
	// ProviderResponseHeaderTimeout bounds the wait for streaming inference
	// and probe response headers.
	ProviderResponseHeaderTimeout = 10 * time.Second
	// ProviderResponseBytes bounds a model provider response body that is not
	// a stream. Streams are decoded incrementally and bounded by time.
	ProviderResponseBytes = 16 << 20
	// MaxProviderAttempts bounds the provider attempts of one request: a
	// configured model's primary and fallbacks, or the request's BYOK accounts
	// for the selected provider. Each attempt is one outbound request, so the
	// bound limits how far fast failures amplify.
	MaxProviderAttempts = 8
)

// ModelCatalogSetting is the setting key of the YAML model catalog document.
const ModelCatalogSetting = "model_catalog"

// CustomEndpointsSetting is the setting key of the comma-separated base URLs
// that stack-catalog providers and request accounts may use as a custom
// endpoint.
const CustomEndpointsSetting = "custom_endpoints"

// ExtensionsSetting is the setting key of the YAML operator extension
// configuration document.
const ExtensionsSetting = "extensions"

// InferenceRequestBudgetSetting is the setting key for the inference execution budget.
const InferenceRequestBudgetSetting = "inference_request_budget"

const defaultInferenceRequestBudget = 4*time.Minute + 30*time.Second

// ReasoningSealKeySetting is the setting key of the secret that seals the
// reasoning value the Responses route returns in encrypted_content. Replicas
// that serve one conversation share it. Unset, each process uses its own random
// key, so replayed reasoning is dropped after a restart or on another replica.
const ReasoningSealKeySetting = "reasoning_seal_key"

// MinReasoningSealKeyBytes is the shortest accepted reasoning seal key.
const MinReasoningSealKeyBytes = 32

// AgentObservabilityTokenSetting is the setting key of the Agent
// Observability bearer token. The token is read only by ResolveAuthSecret,
// after the other settings and the model configuration are validated.
const AgentObservabilityTokenSetting = "agento11y_token"

// AgentObservabilitySettings selects the Agent Observability exporter.
type AgentObservabilitySettings struct {
	Enabled  bool
	Protocol AgentObservabilityProtocol
	Endpoint string
	TLS      bool
}

// Settings contains every plugin setting.
type Settings struct {
	// ModelCatalog is the operator catalog document. Without one, see
	// [Settings.HasModelCatalog], the Gateway serves no configured models.
	ModelCatalog string
	Extensions   string
	// InferenceRequestBudget bounds each logical inference call.
	InferenceRequestBudget time.Duration
	Access                 auth.AccessPolicy
	AgentObservability     AgentObservabilitySettings
	// Endpoints are the custom endpoints customers may use.
	Endpoints outbound.CustomEndpoints
	// ReasoningSealKey seals reasoning values. Empty selects a per-process key.
	ReasoningSealKey string
}

// SettingName returns the environment variable of a plugin setting key, as
// Grafana derives it from the [plugin.grafana-aigateway-app] section.
func SettingName(key string) string {
	return SettingEnvironmentPrefix + strings.ToUpper(key)
}

// environment reads typed settings and keeps the first invalid one. An unset
// or empty variable selects the default.
type environment struct {
	lookup LookupEnv
	err    error
}

func (e *environment) raw(key string) (string, string, bool) {
	name := SettingName(key)
	value, ok := e.lookup(name)
	return name, value, ok && value != ""
}

func (e *environment) invalid(name string) {
	if e.err == nil {
		e.err = fmt.Errorf("config: %s has an invalid value", name)
	}
}

func (e *environment) string(key, fallback string) string {
	if _, value, ok := e.raw(key); ok {
		return value
	}
	return fallback
}

func (e *environment) bool(key string, fallback bool) bool {
	name, value, ok := e.raw(key)
	if !ok {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		e.invalid(name)
	}
	return parsed
}

func (e *environment) duration(key string, fallback time.Duration) time.Duration {
	name, value, ok := e.raw(key)
	if !ok {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		e.invalid(name)
	}
	return parsed
}

// ParseSettings reads and validates the plugin settings from the environment.
func ParseSettings(lookupEnv LookupEnv) (Settings, error) {
	env := environment{lookup: lookupEnv}
	settings := Settings{
		ModelCatalog:           env.string(ModelCatalogSetting, ""),
		Extensions:             env.string(ExtensionsSetting, ""),
		InferenceRequestBudget: env.duration(InferenceRequestBudgetSetting, defaultInferenceRequestBudget),
		ReasoningSealKey:       env.string(ReasoningSealKeySetting, ""),
		AgentObservability: AgentObservabilitySettings{
			Enabled:  env.bool("agento11y_enabled", false),
			Protocol: AgentObservabilityProtocol(env.string("agento11y_protocol", string(AgentObservabilityGRPC))),
			Endpoint: env.string("agento11y_endpoint", ""),
			TLS:      env.bool("agento11y_tls", true),
		},
	}
	if env.err != nil {
		return Settings{}, env.err
	}
	endpoints, err := outbound.ParseCustomEndpoints(env.string(CustomEndpointsSetting, ""))
	if err != nil {
		return Settings{}, fmt.Errorf("config: %s has an invalid entry: %w", SettingName(CustomEndpointsSetting), err)
	}
	settings.Endpoints = endpoints
	access, err := auth.ParseAccessPolicy(env.string("access_mode", ""), env.string("access_internal_services", ""))
	if err != nil {
		return Settings{}, err
	}
	settings.Access = access
	if err := settings.Validate(); err != nil {
		return Settings{}, err
	}
	return settings, nil
}

// HasModelCatalog reports whether the operator catalog is set: an unset,
// empty or whitespace-only document means none.
func (settings Settings) HasModelCatalog() bool {
	return strings.TrimSpace(settings.ModelCatalog) != ""
}

// Validate validates the settings without performing I/O.
func (settings Settings) Validate() error {
	if len(settings.ModelCatalog) > MaxModelCatalogBytes {
		return fmt.Errorf("config: %s exceeds %d bytes", SettingName(ModelCatalogSetting), MaxModelCatalogBytes)
	}
	if key := settings.ReasoningSealKey; key != "" && len(key) < MinReasoningSealKeyBytes {
		return fmt.Errorf("config: %s must be at least %d bytes", SettingName(ReasoningSealKeySetting), MinReasoningSealKeyBytes)
	}
	return settings.AgentObservability.validate()
}

var ambientAgentObservabilityEnvironment = []string{
	"AGENTO11Y_ENDPOINT", "SIGIL_ENDPOINT",
	"AGENTO11Y_PROTOCOL", "SIGIL_PROTOCOL",
	"AGENTO11Y_INSECURE", "SIGIL_INSECURE",
	"AGENTO11Y_HEADERS", "SIGIL_HEADERS",
	"AGENTO11Y_AUTH_MODE", "SIGIL_AUTH_MODE",
	"AGENTO11Y_AUTH_TENANT_ID", "SIGIL_AUTH_TENANT_ID",
	"AGENTO11Y_AUTH_TOKEN", "SIGIL_AUTH_TOKEN",
	"AGENTO11Y_AGENT_NAME", "SIGIL_AGENT_NAME",
	"AGENTO11Y_AGENT_VERSION", "SIGIL_AGENT_VERSION",
	"AGENTO11Y_USER_ID", "SIGIL_USER_ID",
	"AGENTO11Y_TAGS", "SIGIL_TAGS",
	"AGENTO11Y_CONTENT_CAPTURE_MODE", "SIGIL_CONTENT_CAPTURE_MODE",
	"AGENTO11Y_DEBUG", "SIGIL_DEBUG",
	"AGENTO11Y_REDACT_INPUT_MESSAGES", "SIGIL_REDACT_INPUT_MESSAGES",
	"AGENTO11Y_EXPORT_TIMEOUT_MS", "SIGIL_EXPORT_TIMEOUT_MS",
	"AGENTO11Y_MAX_RETRIES", "SIGIL_MAX_RETRIES",
	"AGENTO11Y_MAX_BACKOFF_MS", "SIGIL_MAX_BACKOFF_MS",
	"AGENTO11Y_QUEUE_SIZE", "SIGIL_QUEUE_SIZE",
	"AGENTO11Y_ENABLE_EXPERIMENTAL_FEATURES", "AGENTO11Y_USE_EXPERIMENTAL_OTEL", "SIGIL_USE_EXPERIMENTAL_OTEL",
}

func (settings AgentObservabilitySettings) validate() error {
	if !settings.Enabled {
		return nil
	}
	if settings.Protocol != AgentObservabilityGRPC && settings.Protocol != AgentObservabilityHTTP {
		return fmt.Errorf("config: agent observability protocol must be grpc or http")
	}
	if strings.TrimSpace(settings.Endpoint) != settings.Endpoint || settings.Endpoint == "" {
		return fmt.Errorf("config: agent observability endpoint is required without surrounding whitespace")
	}
	if err := validateAgentObservabilityEndpoint(settings.Protocol, settings.Endpoint, settings.TLS); err != nil {
		return err
	}
	return nil
}

// ResolveAuthSecret reads the bearer token setting once without including
// its value in failures.
func (settings AgentObservabilitySettings) ResolveAuthSecret(lookupEnv LookupEnv) (string, error) {
	if !settings.Enabled {
		return "", nil
	}
	if lookupEnv == nil {
		return "", fmt.Errorf("config: agent observability auth secret is unavailable")
	}
	secret, ok := lookupEnv(SettingName(AgentObservabilityTokenSetting))
	if !ok || strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("config: agent observability auth secret is unavailable")
	}
	if strings.TrimSpace(secret) != secret {
		return "", fmt.Errorf("config: agent observability auth secret is invalid")
	}
	return secret, nil
}

// ValidateAmbientEnvironment rejects the SDK's independent environment layer.
// Gateway-owned GF_PLUGIN_* settings are the only configuration
// source; this prevents NewClient from importing ambient identity, tags,
// headers, endpoints, auth, or capture policy behind the validated settings.
func (settings AgentObservabilitySettings) ValidateAmbientEnvironment(lookupEnv LookupEnv) error {
	if !settings.Enabled {
		return nil
	}
	return ValidateAgentSDKEnvironment(lookupEnv)
}

// ValidateAgentSDKEnvironment rejects ambient capture and transport overrides.
func ValidateAgentSDKEnvironment(lookupEnv LookupEnv) error {
	if lookupEnv == nil {
		return nil
	}
	for _, name := range ambientAgentObservabilityEnvironment {
		if value, ok := lookupEnv(name); ok && strings.TrimSpace(value) != "" {
			return fmt.Errorf("config: ambient agent observability SDK environment is not allowed")
		}
	}
	return nil
}

func validateAgentObservabilityEndpoint(protocol AgentObservabilityProtocol, endpoint string, tlsEnabled bool) error {
	if strings.Contains(endpoint, "://") {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("config: agent observability endpoint must be an absolute credential-free endpoint without query or fragment")
		}
		expectedScheme := "http"
		if tlsEnabled {
			expectedScheme = "https"
		}
		if parsed.Scheme != expectedScheme {
			return fmt.Errorf("config: agent observability endpoint scheme must match TLS setting")
		}
		if protocol == AgentObservabilityGRPC && parsed.Path != "" {
			return fmt.Errorf("config: agent observability grpc endpoint must not contain a path")
		}
		return nil
	}
	if protocol == AgentObservabilityHTTP {
		return fmt.Errorf("config: agent observability http endpoint must include an http or https scheme")
	}
	if strings.ContainsAny(endpoint, "@/?#") {
		return fmt.Errorf("config: agent observability grpc endpoint must be a credential-free host:port")
	}
	if _, _, err := net.SplitHostPort(endpoint); err != nil {
		return fmt.Errorf("config: agent observability grpc endpoint must use host:port syntax")
	}
	return nil
}
