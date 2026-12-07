package gateway

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/plugin"
	sdkconfig "github.com/grafana/grafana-plugin-sdk-go/config"
	"k8s.io/client-go/rest"

	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
)

// cloudTokenAudience is the audience the Grafana API accepts on an exchanged
// access token.
const cloudTokenAudience = "grafana"

// newCodingAgentKeys builds the key routes' handlers. Without Grafana
// credentials for the access mode, the handlers answer that keys are
// unsupported and create nothing.
func newCodingAgentKeys(settings config.Settings, lookupEnv config.LookupEnv, logger *slog.Logger) (codingagentkeys.Handlers, error) {
	cfg := codingagentkeys.Config{
		Roles:  codingagentkeys.NewRoles(PluginID, manifestdata.LocalManifest().ManifestData.Group),
		Limits: codingagentkeys.DefaultLimits,
		Logger: logger,
	}
	if issuer, reason := newKeyIssuer(settings, lookupEnv); issuer != nil {
		cfg.Grafana = issuer
	} else {
		logger.Info("coding agent keys are unsupported", "reason", reason)
	}
	service, err := codingagentkeys.NewService(cfg)
	if err != nil {
		return codingagentkeys.Handlers{}, err
	}
	return codingagentkeys.NewHandlers(service), nil
}

// newKeyIssuer returns the Grafana client for the access mode, or nil and the
// fixed reason keys are unsupported. A self-hosted Gateway uses the managed
// service account Grafana gives the plugin. A Cloud Gateway issues keys only
// when the operator configures the Grafana API URL and the host provides the
// access policy token and its exchange.
func newKeyIssuer(settings config.Settings, lookupEnv config.LookupEnv) (*grafanaapi.Client, string) {
	switch settings.Access.Mode {
	case gatewayauth.AccessModeSelfHosted:
		return selfHostedKeyIssuer(settings, lookupEnv)
	case gatewayauth.AccessModeCloud:
		return cloudKeyIssuer(settings, lookupEnv)
	default:
		return nil, "unknown access mode"
	}
}

func selfHostedKeyIssuer(settings config.Settings, lookupEnv config.LookupEnv) (*grafanaapi.Client, string) {
	secret, _ := lookupEnv(sdkconfig.AppClientSecret)
	if secret == "" {
		return nil, "the plugin host provides no managed service account token"
	}
	baseURL := settings.GrafanaAPIURL
	if baseURL == "" {
		baseURL, _ = lookupEnv(sdkconfig.AppURL)
	}
	credentials, err := grafanaapi.NewManagedAccount(baseURL, secret)
	if err != nil {
		return nil, "the Grafana URL or managed service account token is invalid"
	}
	client, err := grafanaapi.NewClient(baseURL, nil, credentials)
	if err != nil {
		return nil, "the Grafana URL is invalid"
	}
	return client, ""
}

func cloudKeyIssuer(settings config.Settings, lookupEnv config.LookupEnv) (*grafanaapi.Client, string) {
	if settings.GrafanaAPIURL == "" {
		return nil, "the Grafana API URL setting is not set"
	}
	capToken, _ := lookupEnv(plugin.EnvVarAPIAccessCAPToken)
	exchangeURL, _ := lookupEnv(plugin.EnvVarAPIAccessTokenExchangeURL)
	if capToken == "" || exchangeURL == "" {
		return nil, "the plugin host provides no access policy token exchange"
	}
	if parsed, err := url.Parse(exchangeURL); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || strings.ContainsAny(exchangeURL, "?#") {
		return nil, "the token exchange URL is invalid"
	}
	caFile, _ := lookupEnv(plugin.EnvVarAPIAccessCAFile)
	httpClient, ok := trustedHTTPClient(caFile)
	if !ok {
		return nil, "the certificate authority file is invalid"
	}
	exchanger, err := authn.NewTokenExchangeClient(authn.TokenExchangeConfig{Token: capToken, TokenExchangeURL: exchangeURL}, authn.WithHTTPClient(httpClient))
	if err != nil {
		return nil, "the token exchange is invalid"
	}
	credentials, err := grafanaapi.NewTokenExchange(exchanger, cloudTokenAudience)
	if err != nil {
		return nil, "the token exchange is invalid"
	}
	client, err := grafanaapi.NewClient(settings.GrafanaAPIURL, httpClient, credentials)
	if err != nil {
		return nil, "the Grafana API URL is invalid"
	}
	return client, ""
}

// trustedHTTPClient returns an HTTP client that verifies certificates against
// the certificate authority file, when there is one, and the system roots
// otherwise, and reports whether the file could be read. It never skips
// verification and never follows a redirect, so a credential goes only where it
// was configured to go.
func trustedHTTPClient(caFile string) (*http.Client, bool) {
	client := &http.Client{Timeout: grafanaapi.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if caFile == "" {
		return client, true
	}
	tlsConfig, err := rest.TLSConfigFor(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CAFile: caFile}})
	if err != nil {
		return nil, false
	}
	client.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	return client, true
}
