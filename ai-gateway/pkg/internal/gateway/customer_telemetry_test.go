package gateway

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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
		fileEnv     = "GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN_FILE"
		originsEnv  = "GF_PLUGIN_CUSTOMER_TELEMETRY_OTLP_ORIGINS"
		tokenCanary = "fake-file-write-canary"
		readCanary  = "fake-api-access-read-canary"
	)
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	invalid := filepath.Join(dir, "invalid")
	empty := filepath.Join(dir, "empty")
	require.NoError(t, os.WriteFile(token, []byte(tokenCanary+"\n"), 0o600))
	require.NoError(t, os.WriteFile(invalid, []byte(tokenCanary+"\nextra"), 0o600))
	require.NoError(t, os.WriteFile(empty, nil, 0o600))

	for _, tc := range []struct {
		name, path, mode, envOverride    string
		active, log                      bool
		observability, selfObservability string
		wantReason                       string
	}{
		{name: "unset"},
		{name: "missing", path: filepath.Join(dir, "missing"), log: true},
		{name: "empty", path: empty, log: true},
		{name: "invalid", path: invalid, log: true},
		{name: "no settings read authority", path: token, envOverride: plugin.EnvVarAPIAccessCAPToken, log: true},
		{name: "no explicitly approved egress", path: token, envOverride: originsEnv, log: true},
		{name: "disabled outside Cloud", path: token, mode: "self-hosted"},
		{name: "SDK self-observability", path: token, selfObservability: "TRUE", log: true, wantReason: "OpenTelemetry SDK self-observability is enabled"},
		{name: "SDK observability takes precedence", path: token, observability: "true", selfObservability: "false", log: true, wantReason: "OpenTelemetry SDK self-observability is enabled"},
		{name: "SDK observability explicitly disabled", path: token, observability: "false", selfObservability: "true", active: true},
		{name: "ready with unavailable settings", path: token, active: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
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
			if tc.path != "" {
				env[fileEnv] = tc.path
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
			for _, value := range []string{tokenCanary, readCanary, dir} {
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
