package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const (
	metricStoreEnv       = "GF_PLUGIN_CUSTOMER_TELEMETRY_METRIC_STORE"
	metricDSNEnv         = "GF_PLUGIN_CUSTOMER_TELEMETRY_MYSQL_DSN"
	metricShardsEnv      = "GF_PLUGIN_CUSTOMER_TELEMETRY_METRIC_SHARDS"
	selfHostedMetricsEnv = "GF_PLUGIN_CUSTOMER_TELEMETRY_SELF_HOSTED_METRICS"
	metricTestDSN        = "test:synthetic-dsn-canary@tcp(127.0.0.1:1)/metrics"
)

func TestConfigureMetricStore(t *testing.T) {
	const cloud, oss = auth.AccessModeCloud, auth.AccessModeSelfHosted
	for _, tc := range []struct {
		name   string
		access auth.AccessMode
		env    map[string]string
		want   string
		shards int
	}{
		{"cloud default", cloud, map[string]string{metricDSNEnv: metricTestDSN}, "mysql", 8},
		{"cloud missing database", cloud, nil, "", 0},
		{"cloud rejects memory", cloud, map[string]string{metricStoreEnv: "memory"}, "", 0},
		{"empty selector", cloud, map[string]string{metricStoreEnv: "", metricDSNEnv: metricTestDSN}, "", 0},
		{"explicit migration", cloud, map[string]string{metricStoreEnv: "direct"}, "direct", 0},
		{"direct with database", cloud, map[string]string{metricStoreEnv: "direct", metricDSNEnv: metricTestDSN}, "", 0},
		{"direct with shards", cloud, map[string]string{metricStoreEnv: "direct", metricShardsEnv: "8"}, "", 0},
		{"one shard", cloud, map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: "1"}, "mysql", 1},
		{"maximum shards", cloud, map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: "256"}, "mysql", 256},
		{"too many shards", cloud, map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: "257"}, "", 0},
		{"zero shards", cloud, map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: "0"}, "", 0},
		{"empty shards", cloud, map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: ""}, "", 0},
		{"oss default", oss, nil, "memory", 0},
		{"oss memory", oss, map[string]string{metricStoreEnv: "memory"}, "memory", 0},
		{"oss HA", oss, map[string]string{metricStoreEnv: "mysql", metricDSNEnv: metricTestDSN, metricShardsEnv: "3"}, "mysql", 3},
		{"oss implicit HA denied", oss, map[string]string{metricDSNEnv: metricTestDSN}, "", 0},
		{"oss shards without database", oss, map[string]string{metricShardsEnv: "1"}, "", 0},
		{"oss direct denied", oss, map[string]string{metricStoreEnv: "direct"}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opts customertelemetry.OTLPDeliveryOptions
			db, ok := configureMetricStore(tc.access, lookup(tc.env), &opts)
			require.Equal(t, tc.want != "", ok)
			assert.Equal(t, tc.shards, opts.MetricShards)
			if tc.want == "mysql" {
				require.NotNil(t, db)
				assert.IsType(t, (*metricstore.MySQL)(nil), opts.MetricStore)
				assert.Zero(t, db.Stats().OpenConnections)
				require.NoError(t, db.Close())
			} else {
				require.Nil(t, db)
				if tc.want == "memory" {
					assert.IsType(t, (*metricstore.Memory)(nil), opts.MetricStore)
				} else {
					assert.Nil(t, opts.MetricStore)
				}
			}
		})
	}
}

func TestGateway_CustomerMetricStore(t *testing.T) {
	var claims authn.Claims[authn.AccessTokenClaims]
	claims.Rest.Namespace = testNamespace
	claims.Rest.Actor = &authn.ActorClaims{IDTokenClaims: authn.IDTokenClaims{Type: types.TypeUser, Identifier: "demo"}}
	stack, err := customertelemetry.StackFromCaller((auth.AccessPolicy{}).DecideCatalog(authn.NewAccessTokenAuthInfo(claims), testNamespace))
	require.NoError(t, err)
	t.Run("self-hosted opt-in enables only authorized metrics", func(t *testing.T) {
		h, recv := recordSelfHostedCatalog(t)
		d := h.gateway.sinks.customer
		lease, policy, err := d.Metrics.Acquire(t.Context(), stack)
		require.NoError(t, err)
		defer lease.Release()
		require.True(t, policy.Allows(stack, customertelemetry.SignalMetrics, time.Now()))
		require.False(t, policy.Allows(stack, customertelemetry.SignalTraces, time.Now()))
		require.False(t, policy.Allows(stack, customertelemetry.SignalGenerations, time.Now()))
		_, _, err = d.Traces.Acquire(t.Context(), stack)
		require.Error(t, err)
		_, _, err = d.Generations.Acquire(t.Context(), stack)
		require.Error(t, err)
		require.NoError(t, lease.Value().ForceFlush(t.Context()))
		recv.mu.Lock()
		defer recv.mu.Unlock()
		assert.Equal(t, 1, recv.reads[testNamespace])
		assert.Empty(t, recv.metrics, "memory flush must not bypass the publisher")
		assert.Empty(t, recv.spans)
	})
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"missing database", nil},
		{"invalid database", map[string]string{metricDSNEnv: "synthetic-dsn-canary"}},
		{"private setting", map[string]string{metricStoreEnv: "synthetic-dsn-canary"}},
		{"reject memory", map[string]string{metricStoreEnv: "memory"}},
		{"invalid shard count", map[string]string{metricDSNEnv: metricTestDSN, metricShardsEnv: "257"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newRecordingHarnessWithStore(t, false, http.StatusNotFound, tc.env)
			s := h.gateway.sinks
			require.Nil(t, s.metricDB)
			status, body := do(t, recordingBYOKRequest(t, h, testNamespace, false))
			require.Equal(t, http.StatusOK, status, body)
			_, _, err := s.customer.Metrics.Acquire(t.Context(), stack)
			require.Error(t, err)
			l, policy, err := s.customer.Generations.Acquire(t.Context(), stack)
			require.NoError(t, err)
			defer l.Release()
			assert.True(t, policy.Allows(stack, customertelemetry.SignalTraces, time.Now()))
			assert.False(t, policy.Allows(stack, customertelemetry.SignalMetrics, time.Now()))
			assert.Contains(t, h.logs.String(), "customer metric delivery disabled")
			assert.NotContains(t, h.logs.String(), "synthetic-dsn-canary")
		})
	}
	t.Run("database outage and shutdown", func(t *testing.T) {
		h, recv := newRecordingHarnessWithStore(t, false, http.StatusNotFound, map[string]string{metricDSNEnv: metricTestDSN})
		db := h.gateway.sinks.metricDB
		require.NotNil(t, db)
		status, body := do(t, recordingBYOKRequest(t, h, testNamespace, false))
		require.Equal(t, http.StatusOK, status, body)
		lease, _, err := h.gateway.sinks.customer.Metrics.Acquire(t.Context(), stack)
		require.NoError(t, err)
		err = lease.Value().ForceFlush(t.Context())
		lease.Release()
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "synthetic-dsn-canary")
		h.gateway.Close()
		assert.ErrorContains(t, db.PingContext(t.Context()), "database is closed")
		assert.NotContains(t, h.logs.String(), "synthetic-dsn-canary")
		recv.mu.Lock()
		defer recv.mu.Unlock()
		assert.Empty(t, recv.metrics)
	})
}

func TestGateway_SelfHostedStoreCannotEnableExport(t *testing.T) {
	for _, flag := range []string{"", "false", "typo", "true"} {
		t.Run(flag, func(t *testing.T) {
			env := map[string]string{
				selfHostedMetricsEnv: flag, metricStoreEnv: "mysql", metricDSNEnv: metricTestDSN,
				"GF_PLUGIN_CUSTOMER_TELEMETRY_TOKEN":        recordingWriteToken,
				"GF_PLUGIN_CUSTOMER_TELEMETRY_OTLP_ORIGINS": "https://otlp.example",
				pluginauth.EnvVarAPIAccessRouterURL:         "https://router.example",
				pluginauth.EnvVarAPIAccessTokenExchangeURL:  "https://signer.example/exchange",
				pluginauth.EnvVarAPIAccessCAPToken:          "test-policy-canary",
			}
			if flag == "true" {
				delete(env, pluginauth.EnvVarAPIAccessCAPToken)
			}
			h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: env})
			assert.Nil(t, h.gateway.sinks.customer)
			assert.Nil(t, h.gateway.sinks.metricDB)
			assert.NotContains(t, h.logs.String(), "synthetic-dsn-canary")
		})
	}
}

func recordSelfHostedCatalog(t *testing.T) (*harness, *recordingReceiver) {
	t.Helper()
	h, recv := newRecordingHarnessWithStore(t, false, http.StatusNotFound, map[string]string{
		"GF_PLUGIN_ACCESS_MODE": "self-hosted", selfHostedMetricsEnv: "true",
	})
	require.Nil(t, h.gateway.sinks.metricDB)
	h.createTeamCatalog(t)
	user := bearer(h.host.AddServiceAccount("catalog-user-canary", testNamespace))
	status, body := do(t, chatRequest(t, h.catalogURL("v1/chat/completions"), `{"model":"team","max_completion_tokens":16,"messages":[{"role":"user","content":"catalog-prompt-canary"}]}`, user))
	require.Equal(t, http.StatusOK, status, body)
	return h, recv
}
