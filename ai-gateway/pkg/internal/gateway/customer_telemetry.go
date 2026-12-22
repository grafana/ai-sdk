package gateway

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/authlib/authn"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"k8s.io/client-go/rest"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

func newCustomerTelemetry(mode auth.AccessMode, env config.LookupEnv, logger *slog.Logger, observeOmission func(string, string), keyIssuer codingagentkeys.Issuer) (*customertelemetry.OTLPDelivery, *sql.DB) {
	switch mode {
	case auth.AccessModeSelfHosted:
		enabled, _ := env(config.SettingName("customer_telemetry_self_hosted_metrics"))
		if enabled != "true" {
			return nil, nil
		}
	case auth.AccessModeCloud:
	default:
		return nil, nil
	}
	token, configured := env(config.SettingName("customer_telemetry_token"))
	if !configured {
		return nil, nil
	}
	if err := config.ValidateAgentSDKEnvironment(os.LookupEnv); err != nil {
		logger.Warn("customer telemetry delivery unavailable", "reason", "ambient SDK configuration")
		return nil, nil
	}
	observability, _ := env("OTEL_GO_X_OBSERVABILITY")
	if observability == "" {
		observability, _ = env("OTEL_GO_X_SELF_OBSERVABILITY")
	}
	if strings.EqualFold(observability, "true") {
		logger.Warn("customer telemetry delivery unavailable", "reason", "OpenTelemetry SDK self-observability is enabled")
		return nil, nil
	}
	credential, err := customertelemetry.NewWriteCredential(token)
	if err != nil {
		logger.Warn("customer telemetry delivery unavailable", "reason", err.Error())
		return nil, nil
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
	allowed := map[customertelemetry.Signal][]string{customertelemetry.SignalMetrics: sources}
	if mode == auth.AccessModeCloud {
		allowed[customertelemetry.SignalGenerations] = sources
		allowed[customertelemetry.SignalTraces] = sources
	}
	options := customertelemetry.OTLPDeliveryOptions{
		Settings: customertelemetry.AgentO11ySettingsOptions{
			Router: rest.Config{Host: router, TLSClientConfig: rest.TLSClientConfig{
				CAFile: routerCA, Insecure: insecure == "true",
			}},
			Signer:         authn.TokenExchangeConfig{TokenExchangeURL: exchange, Token: serviceCAP},
			AllowedOrigins: allowed,
			Timeout:        time.Second, Validity: time.Minute,
		},
		WriteCredential: credential, Logger: logger, ObserveOmission: observeOmission,
		OwnerLookup: codingagentkeys.NewOwnerLookup(keyIssuer),
	}
	db, valid := configureMetricStore(mode, env, &options)
	if !valid {
		logger.Warn("customer metric delivery disabled", "reason", "invalid metric store configuration")
		if mode == auth.AccessModeSelfHosted {
			return nil, nil
		}
		delete(allowed, customertelemetry.SignalMetrics)
	}
	delivery, err := customertelemetry.NewOTLPDelivery(options)
	if err != nil {
		if db != nil {
			_ = db.Close()
		}
		logger.Warn("customer telemetry delivery unavailable", "reason", "invalid settings or OTLP configuration")
		return nil, nil
	}
	return delivery, db
}

// A nil store selects direct export. Only the explicit Cloud migration
// mode can request it. Configuration failures must remove metric authority.
func configureMetricStore(mode auth.AccessMode, env config.LookupEnv, options *customertelemetry.OTLPDeliveryOptions) (*sql.DB, bool) {
	backend, configured := env(config.SettingName("customer_telemetry_metric_store"))
	dsn, hasDSN := env(config.SettingName("customer_telemetry_mysql_dsn"))
	rawShards, hasShards := env(config.SettingName("customer_telemetry_metric_shards"))
	if !configured {
		backend = "mysql"
		if mode == auth.AccessModeSelfHosted {
			backend = "memory"
		}
	}
	switch backend {
	case "direct":
		return nil, mode == auth.AccessModeCloud && !hasDSN && !hasShards
	case "memory":
		if mode != auth.AccessModeSelfHosted || hasDSN || hasShards {
			return nil, false
		}
		options.MetricStore = metricstore.NewMemory(64)
		return nil, true
	case "mysql":
		if !hasDSN {
			return nil, false
		}
		shards := metricstore.DefaultShards
		if hasShards {
			n, err := strconv.ParseUint(rawShards, 10, 16)
			if err != nil || n < 1 || n > metricstore.MaxShards {
				return nil, false
			}
			shards = int(n)
		}
		db, err := metricstore.OpenDB(dsn)
		if err != nil {
			return nil, false
		}
		options.MetricStore = metricstore.NewMySQL(db)
		options.MetricShards = shards
		return db, true
	default:
		return nil, false
	}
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
