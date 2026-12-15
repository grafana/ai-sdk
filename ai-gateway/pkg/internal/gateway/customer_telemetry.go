package gateway

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/grafana/authlib/authn"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"k8s.io/client-go/rest"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
)

func newCustomerTelemetry(mode auth.AccessMode, env config.LookupEnv, logger *slog.Logger, observeOmission func(string, string), keyIssuer codingagentkeys.Issuer) *customertelemetry.OTLPDelivery {
	if mode != auth.AccessModeCloud {
		return nil
	}
	token, configured := env(config.SettingName("customer_telemetry_token"))
	if !configured {
		return nil
	}
	if err := config.ValidateAgentSDKEnvironment(os.LookupEnv); err != nil {
		logger.Warn("customer telemetry delivery unavailable", "reason", "ambient SDK configuration")
		return nil
	}
	observability, _ := env("OTEL_GO_X_OBSERVABILITY")
	if observability == "" {
		observability, _ = env("OTEL_GO_X_SELF_OBSERVABILITY")
	}
	if strings.EqualFold(observability, "true") {
		logger.Warn("customer telemetry delivery unavailable", "reason", "OpenTelemetry SDK self-observability is enabled")
		return nil
	}
	credential, err := customertelemetry.NewWriteCredential(token)
	if err != nil {
		logger.Warn("customer telemetry delivery unavailable", "reason", err.Error())
		return nil
	}

	origins, _ := env(config.SettingName("customer_telemetry_otlp_origins"))
	router := apiAccessEnv(env, pluginauth.EnvVarAPIAccessRouterURL)
	routerCA := apiAccessEnv(env, pluginauth.EnvVarAPIAccessCAFile)
	insecure := apiAccessEnv(env, pluginauth.EnvVarAPIAccessInsecureTLS)
	exchange := apiAccessEnv(env, pluginauth.EnvVarAPIAccessTokenExchangeURL)
	serviceCAP := apiAccessEnv(env, pluginauth.EnvVarAPIAccessCAPToken)
	sources := strings.Split(origins, ",")
	for i := range sources {
		sources[i] = strings.TrimSpace(sources[i])
	}
	delivery, err := customertelemetry.NewOTLPDelivery(customertelemetry.OTLPDeliveryOptions{
		Settings: customertelemetry.AgentO11ySettingsOptions{
			Router: rest.Config{Host: router, TLSClientConfig: rest.TLSClientConfig{
				CAFile: routerCA, Insecure: insecure == "true",
			}},
			Signer: authn.TokenExchangeConfig{TokenExchangeURL: exchange, Token: serviceCAP},
			AllowedOrigins: map[customertelemetry.Signal][]string{
				customertelemetry.SignalGenerations: sources,
				customertelemetry.SignalTraces:      sources,
				customertelemetry.SignalMetrics:     sources,
			},
			Timeout: time.Second, Validity: time.Minute,
		},
		WriteCredential: credential, Logger: logger, ObserveOmission: observeOmission,
		OwnerLookup: codingagentkeys.NewOwnerLookup(keyIssuer),
	})
	if err != nil {
		logger.Warn("customer telemetry delivery unavailable", "reason", "invalid settings or OTLP configuration")
		return nil
	}
	return delivery
}

func apiAccessEnv(env config.LookupEnv, name string) string {
	if value, _ := env(name); value != "" {
		return value
	}
	value, _ := env(strings.TrimPrefix(name, "GF_"))
	return value
}

func reportCustomerClose(logger *slog.Logger, err error) {
	if err == nil {
		return
	}
	reason := "cleanup"
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, customertelemetry.ErrPoolTimeout) {
		reason = "timeout"
	}
	logger.Warn("customer telemetry shutdown incomplete", "reason", reason)
}
