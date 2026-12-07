package gateway

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestGateway_CustomerTelemetryStartupPreservesInference(t *testing.T) {
	const (
		tokenEnv    = "GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN"
		originsEnv  = "GF_PLUGIN_CUSTOMER_TELEMETRY_OTLP_ORIGINS"
		tokenCanary = "fake-host-write-canary"
		readCanary  = "fake-api-access-read-canary"
	)
	for _, tc := range []struct {
		name, token, mode, envOverride   string
		active, log, legacyFile          bool
		observability, selfObservability string
		wantReason                       string
	}{
		{name: "unset", envOverride: tokenEnv},
		{name: "legacy file setting only", legacyFile: true, envOverride: tokenEnv},
		{name: "empty", log: true},
		{name: "invalid", token: tokenCanary + "\nextra", log: true},
		{name: "no settings read authority", token: tokenCanary, envOverride: plugin.EnvVarAPIAccessCAPToken, log: true},
		{name: "no explicitly approved egress", token: tokenCanary, envOverride: originsEnv, log: true},
		{name: "disabled outside Cloud", token: tokenCanary, mode: "self-hosted"},
		{name: "SDK self-observability", token: tokenCanary, selfObservability: "TRUE", log: true, wantReason: "OpenTelemetry SDK self-observability is enabled"},
		{name: "SDK observability takes precedence", token: tokenCanary, observability: "true", selfObservability: "false", log: true, wantReason: "OpenTelemetry SDK self-observability is enabled"},
		{name: "SDK observability explicitly disabled", token: tokenCanary, observability: "false", selfObservability: "true", active: true},
		{name: "ready with unavailable settings", token: tokenCanary, active: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				tokenEnv:                               tc.token,
				originsEnv:                             "https://otlp.example",
				plugin.EnvVarAPIAccessRouterURL:        "https://router.example",
				plugin.EnvVarAPIAccessTokenExchangeURL: "https://signer.example/exchange",
				plugin.EnvVarAPIAccessCAPToken:         readCanary,
			}
			if tc.observability != "" {
				env["OTEL_GO_X_OBSERVABILITY"] = tc.observability
			}
			if tc.selfObservability != "" {
				env["OTEL_GO_X_SELF_OBSERVABILITY"] = tc.selfObservability
			}
			if tc.legacyFile {
				env["GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN_FILE"] = "/legacy/token"
			}
			if tc.mode != "" {
				env["GF_PLUGIN_ACCESS_MODE"] = tc.mode
			}
			delete(env, tc.envOverride)

			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: env})
			if tc.active {
				assert.NotNil(t, h.gateway.sinks.customer)
			} else {
				assert.Nil(t, h.gateway.sinks.customer)
			}
			if tc.mode == "" {
				status, body := do(t, languageRequest(t, t.Context(), h.url("language-model"), unaryBody, false,
					accessToken(h.serviceToken(t, testInternalService))))
				require.Equal(t, http.StatusOK, status, body)
			} else {
				assert.NotNil(t, h.gateway.Handler())
			}
			logs := h.logs.String()
			assert.Equal(t, tc.log, strings.Contains(logs, "customer telemetry delivery unavailable"))
			if tc.wantReason != "" {
				assert.Contains(t, logs, tc.wantReason)
			}
			for _, value := range []string{tokenCanary, readCanary} {
				assert.NotContains(t, logs, value)
			}
		})
	}
}

func TestCustomerTelemetry_CloseDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		class string
	}{
		{"complete", nil, ""},
		{"cleanup", errors.New("private-error-canary"), "cleanup"},
		{"context deadline", errors.Join(context.DeadlineExceeded, errors.New("private-error-canary")), "timeout"},
		{"pool deadline", customertelemetry.ErrPoolTimeout, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&out, nil))
			reportCustomerClose(logger, tc.err)
			if tc.class == "" {
				assert.Empty(t, out.String())
				return
			}
			assert.Contains(t, out.String(), "level=WARN")
			assert.Contains(t, out.String(), "reason="+tc.class)
			assert.NotContains(t, out.String(), "canary")
		})
	}
}
