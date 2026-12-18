package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/grafana/grafana-app-sdk/plugin"
	pluginauth "github.com/grafana/grafana-plugin-sdk-go/backend/auth"
	"github.com/hashicorp/go-hclog"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

func TestPluginID_MatchesPluginMetadata(t *testing.T) {
	raw, err := os.ReadFile("../../../src/plugin.json")
	require.NoError(t, err)
	var metadata struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(raw, &metadata))
	assert.Equal(t, metadata.ID, PluginID)
}

type startupEnvironment struct {
	values  map[string]string
	secrets map[string]int
}

func newStartupEnvironment(t *testing.T, providerURL string) *startupEnvironment {
	t.Helper()
	host, err := platformhost.New(platformhost.Config{Topology: platformhost.TopologyCloud, PluginID: PluginID, Group: "aigateway.ext.grafana.app", Version: "v1alpha1"})
	require.NoError(t, err)
	keys, err := host.JWKS()
	require.NoError(t, err)
	return &startupEnvironment{
		values: map[string]string{
			"GF_PLUGIN_MODEL_CATALOG": modelCatalog(providerURL, false),
			"GF_PLUGIN_ACCESS_MODE":   "cloud",
			"GRAFANA_JWKS":            string(keys),
			"ANTHROPIC_SECRET":        providerSecret,
		},
		secrets: map[string]int{},
	}
}

func (e *startupEnvironment) lookup(name string) (string, bool) {
	if name == "ANTHROPIC_SECRET" || name == "GF_PLUGIN_AGENTO11Y_TOKEN" || name == extensionSecretVariable {
		e.secrets[name]++
	}
	value, ok := e.values[name]
	return value, ok
}

func (e *startupEnvironment) start(t *testing.T) (*Gateway, string, error) {
	t.Helper()
	return e.startWith(t, nil, nil)
}

func (e *startupEnvironment) startWith(t *testing.T, extensions []extension.Definition, mandatory []string) (*Gateway, string, error) {
	t.Helper()
	var logs bytes.Buffer
	gw, err := New(Options{LookupEnv: e.lookup, Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Registerer: prometheus.NewRegistry(), Extensions: extensions, Mandatory: mandatory, TenantTypes: typesOf(extensions)})
	if gw != nil {
		t.Cleanup(gw.Close)
	}
	return gw, logs.String(), err
}

func unsetAmbientAgentObservabilityEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"AGENTO11Y_ENDPOINT", "SIGIL_ENDPOINT", "AGENTO11Y_PROTOCOL", "SIGIL_PROTOCOL",
		"AGENTO11Y_INSECURE", "SIGIL_INSECURE", "AGENTO11Y_HEADERS", "SIGIL_HEADERS",
		"AGENTO11Y_AUTH_MODE", "SIGIL_AUTH_MODE", "AGENTO11Y_AUTH_TENANT_ID", "SIGIL_AUTH_TENANT_ID",
		"AGENTO11Y_AUTH_TOKEN", "SIGIL_AUTH_TOKEN", "AGENTO11Y_AGENT_NAME", "SIGIL_AGENT_NAME",
		"AGENTO11Y_AGENT_VERSION", "SIGIL_AGENT_VERSION", "AGENTO11Y_USER_ID", "SIGIL_USER_ID",
		"AGENTO11Y_TAGS", "SIGIL_TAGS", "AGENTO11Y_CONTENT_CAPTURE_MODE", "SIGIL_CONTENT_CAPTURE_MODE",
		"AGENTO11Y_DEBUG", "SIGIL_DEBUG", "AGENTO11Y_REDACT_INPUT_MESSAGES", "SIGIL_REDACT_INPUT_MESSAGES",
	} {
		t.Setenv(name, "")
	}
}

func TestNew_ValidatesBeforeSecrets(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		change  func(map[string]string)
		ambient map[string]string
		message string
	}{
		{name: "missing access mode", change: func(env map[string]string) { delete(env, "GF_PLUGIN_ACCESS_MODE") }, message: "access mode is required"},
		{name: "unknown access mode", change: func(env map[string]string) { env["GF_PLUGIN_ACCESS_MODE"] = "hybrid" }, message: "cloud or self-hosted"},
		{name: "invalid allowlist in self-hosted mode", change: func(env map[string]string) {
			env["GF_PLUGIN_ACCESS_MODE"] = "self-hosted"
			env["GF_PLUGIN_ACCESS_INTERNAL_SERVICES"] = "svc-a,"
		}, message: "must not be empty"},
		{name: "no signing keys with insecure skip", change: func(env map[string]string) {
			delete(env, "GRAFANA_JWKS")
			env[pluginauth.EnvVarInsecureSkipAuthentication] = "true"
		}, message: "GF_JWKS_URL or GF_JWKS"},
		{name: "both signing key sources", change: func(env map[string]string) { env["GRAFANA_JWKS_URL"] = "https://auth.example/jwks" }, message: "only one"},
		{name: "unparsable scalar", change: func(env map[string]string) {
			env["GF_PLUGIN_AGENTO11Y_TLS"] = "password"
		}, message: "GF_PLUGIN_AGENTO11Y_TLS has an invalid value"},
		{name: "legacy settings are ignored", change: func(env map[string]string) {
			env["GRAFANA_AI_GATEWAY_SERVER_PRIVATE_LISTEN_ADDRESS"] = "bad"
			env["GRAFANA_AI_GATEWAY_ACCESS_MODE"] = "cloud"
			delete(env, "GF_PLUGIN_ACCESS_MODE")
		}, message: "access mode is required"},
		{name: "ambient agent observability environment", change: func(env map[string]string) {
			env["GF_PLUGIN_AGENTO11Y_ENABLED"] = "true"
			env["GF_PLUGIN_AGENTO11Y_ENDPOINT"] = "collector.example:4317"
		}, ambient: map[string]string{"SIGIL_TAGS": "private=ambient"}, message: "ambient agent observability SDK environment"},
		{name: "unsupported provider scheme", url: "ftp://provider.example", message: "must use http or https"},
		{name: "credential-bearing provider endpoint", url: "https://user:password@provider.example", message: "userinfo"},
		{name: "malformed credential-bearing provider endpoint", url: "https://user:password@provider.example:port", message: "not a valid URL"},
		{name: "invalid model catalog", change: func(env map[string]string) {
			env["GF_PLUGIN_MODEL_CATALOG"] += "unknown: backend-private\n"
		}, message: "invalid YAML fields or values"},
		{name: "oversized model catalog", change: func(env map[string]string) {
			env["GF_PLUGIN_MODEL_CATALOG"] += "#" + strings.Repeat("x", 64<<10)
		}, message: "GF_PLUGIN_MODEL_CATALOG exceeds 65536 bytes"},
		{name: "oversized blank model catalog", change: func(env map[string]string) {
			env["GF_PLUGIN_MODEL_CATALOG"] = strings.Repeat(" ", 64<<10+1)
		}, message: "GF_PLUGIN_MODEL_CATALOG exceeds 65536 bytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url := tc.url
			if url == "" {
				url = "https://provider.example"
			}
			env := newStartupEnvironment(t, url)
			if tc.change != nil {
				tc.change(env.values)
			}
			for name, value := range tc.ambient {
				t.Setenv(name, value)
			}
			_, logs, err := env.start(t)
			require.ErrorContains(t, err, tc.message)
			assert.Empty(t, env.secrets)
			for _, private := range []string{providerSecret, "private=ambient", "password", "backend-private"} {
				assert.NotContains(t, err.Error(), private)
				assert.NotContains(t, logs, private)
			}
		})
	}
}

func TestNew_BedrockDoesNotRetrieveWorkloadCredentials(t *testing.T) {
	var calls atomic.Int64
	credentials := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer credentials.Close()
	isolateOperatorBedrockAWS(t, credentials.URL)
	for _, tc := range []struct{ fields, wantErr string }{
		{"region: us-east-2", ""},
		{"region: invalid.region", ".region"},
		{"region: us-east-2, serveAllModels: true", "only accept type and region"},
		{"region: us-east-2, modelBlocklist: ['amazon.nova-lite-v1:0']", "only accept type and region"},
	} {
		env := newStartupEnvironment(t, "")
		env.values["GF_PLUGIN_MODEL_CATALOG"] = "providers:\n  aws: {type: bedrock, " + tc.fields + "}\nmodels:\n  assistant:\n    name: Assistant\n    primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}"
		gw, logs, err := env.start(t)
		if tc.wantErr == "" {
			require.NoError(t, err)
			assert.False(t, gw.Idle())
		} else {
			require.ErrorContains(t, err, tc.wantErr)
			assert.NotContains(t, err.Error(), credentials.URL)
		}
		assert.NotContains(t, logs, credentials.URL)
		assert.Empty(t, env.secrets)
		assert.Zero(t, calls.Load())
	}
}

func isolateOperatorBedrockAWS(t *testing.T, credentialsURL string) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
		}
	}
	dir := t.TempDir()
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", dir+"/credentials")
	t.Setenv("AWS_CONFIG_FILE", dir+"/config")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", credentialsURL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ENDPOINT_URL_BEDROCK_RUNTIME", credentialsURL)
}

func TestNew_StartsWithoutModelCatalog(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]string)
	}{
		{name: "unset", change: func(env map[string]string) { delete(env, "GF_PLUGIN_MODEL_CATALOG") }},
		{name: "empty", change: func(env map[string]string) { env["GF_PLUGIN_MODEL_CATALOG"] = "" }},
		{name: "whitespace", change: func(env map[string]string) { env["GF_PLUGIN_MODEL_CATALOG"] = " \n\t" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, "https://provider.example")
			tc.change(env.values)
			gw, _, err := env.start(t)
			require.NoError(t, err)
			assert.False(t, gw.Idle())
			require.NotNil(t, gw.Handler())
			assert.Empty(t, env.secrets)
		})
	}
}

func TestNew_StartsIdleWithoutSigningKeys(t *testing.T) {
	tests := []struct {
		name   string
		change func(map[string]string)
	}{
		{name: "valid settings"},
		{name: "no settings", change: func(env map[string]string) { clear(env) }},
		{name: "invalid settings", change: func(env map[string]string) {
			env["GF_PLUGIN_ACCESS_MODE"] = "hybrid"
			env["GF_PLUGIN_MODEL_CATALOG"] += "unknown: backend-private\n"
		}},
		{name: "insecure skip disabled", change: func(env map[string]string) { env[pluginauth.EnvVarInsecureSkipAuthentication] = "false" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, "https://provider.example")
			delete(env.values, "GRAFANA_JWKS")
			if tc.change != nil {
				tc.change(env.values)
			}
			gw, logs, err := env.start(t)
			require.NoError(t, err)
			assert.True(t, gw.Idle())
			assert.Nil(t, gw.Handler())
			assert.Nil(t, gw.Authenticator())
			assert.Empty(t, env.secrets)
			assert.Empty(t, logs)
			gw.Close()
		})
	}
}

func TestNew_RejectsInvalidRoutesBeforeSecrets(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"invalid ID", "  public:", "  bad id:"},
		{"blank name", "name: Public", "name: ' '"},
		{"blank native model", "model: backend-private", "model: ' '"},
		{"duplicate candidate", "model: backend-private", "model: backend-private\n    fallback:\n      - provider: anthropic-primary\n        model: backend-private"},
		{"duplicate alias", "model: backend-private", "model: backend-private\n    aliases: [alias, alias]"},
		{"canonical alias collision", "model: backend-private", "model: backend-private\n    aliases: [public]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, "https://provider.example")
			catalog := env.values["GF_PLUGIN_MODEL_CATALOG"]
			changed := strings.Replace(catalog, tc.old, tc.replacement, 1)
			require.NotEqual(t, catalog, changed)
			env.values["GF_PLUGIN_MODEL_CATALOG"] = changed
			_, _, err := env.start(t)
			require.ErrorContains(t, err, "config:")
			assert.Empty(t, env.secrets)
		})
	}
}

func TestNew_EnvironmentOnlyStartup(t *testing.T) {
	unsetAmbientAgentObservabilityEnvironment(t)
	var providerCalls int
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { providerCalls++ }))
	defer provider.Close()
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer collector.Close()

	tests := []struct {
		name   string
		change func(map[string]string)
	}{
		{name: "keys URL", change: func(env map[string]string) {
			delete(env, "GRAFANA_JWKS")
			env["GRAFANA_JWKS_URL"] = "http://auth.internal/jwks"
		}},
		{name: "self-hosted", change: func(env map[string]string) { env["GF_PLUGIN_ACCESS_MODE"] = "self-hosted" }},
		{name: "grpc agent observability", change: func(env map[string]string) {
			for name, value := range map[string]string{
				"GF_PLUGIN_AGENTO11Y_ENABLED":  "true",
				"GF_PLUGIN_AGENTO11Y_PROTOCOL": "grpc",
				"GF_PLUGIN_AGENTO11Y_ENDPOINT": "127.0.0.1:1",
				"GF_PLUGIN_AGENTO11Y_TLS":      "false",
				"GF_PLUGIN_AGENTO11Y_TOKEN":    "agent-secret-value",
			} {
				env[name] = value
			}
		}},
		{name: "http agent observability", change: func(env map[string]string) {
			for name, value := range map[string]string{
				"GF_PLUGIN_AGENTO11Y_ENABLED":  "true",
				"GF_PLUGIN_AGENTO11Y_PROTOCOL": "http",
				"GF_PLUGIN_AGENTO11Y_ENDPOINT": collector.URL,
				"GF_PLUGIN_AGENTO11Y_TLS":      "false",
				"GF_PLUGIN_AGENTO11Y_TOKEN":    "agent-secret-value",
			} {
				env[name] = value
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, provider.URL)
			tc.change(env.values)
			gw, logs, err := env.start(t)
			require.NoError(t, err)
			assert.False(t, gw.Idle())
			require.NotNil(t, gw.Handler())
			require.NotNil(t, gw.Authenticator())
			if _, enabled := env.values["GF_PLUGIN_AGENTO11Y_TOKEN"]; enabled {
				assert.Equal(t, 1, env.secrets["GF_PLUGIN_AGENTO11Y_TOKEN"])
			}
			for _, private := range []string{providerSecret, "agent-secret-value", "127.0.0.1:1"} {
				assert.NotContains(t, logs, private)
			}
		})
	}
	assert.Zero(t, providerCalls)
}

func TestNew_ProductionExportWithDefaultTimeoutsClosesWithinTheBudget(t *testing.T) {
	unsetAmbientAgentObservabilityEnvironment(t)
	env := newStartupEnvironment(t, "https://provider.example")
	for name, value := range map[string]string{
		"GF_PLUGIN_AGENTO11Y_ENABLED":  "true",
		"GF_PLUGIN_AGENTO11Y_ENDPOINT": "collector.invalid:4317",
		"GF_PLUGIN_AGENTO11Y_TOKEN":    "agent-secret-value",
	} {
		env.values[name] = value
	}
	gw, _, err := env.start(t)
	require.NoError(t, err)
	started := time.Now()
	gw.Close()
	assert.Less(t, time.Since(started), finalFlushBudget+500*time.Millisecond)
}

func buildPlugin(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds the plugin executable")
	}
	binary := filepath.Join(t.TempDir(), "gpx_aigateway")
	command := exec.Command("go", "build", "-o", binary, ".")
	command.Dir = "../.."
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	return binary
}

type pluginProcess struct {
	host    *platformhost.Host
	process *platformhost.PluginProcess
	server  *httptest.Server
	logs    *syncBuffer
	raw     *syncBuffer
	fake    *fakeAnthropic
}

func launchPlugin(t *testing.T, binary string, env map[string]string) *pluginProcess {
	t.Helper()
	data := manifestdata.LocalManifest().ManifestData
	host, err := platformhost.New(platformhost.Config{Topology: platformhost.TopologyCloud, PluginID: PluginID, Group: data.Group, Version: data.PreferredVersion, Kinds: data.Versions[0].Kinds})
	require.NoError(t, err)
	fake := newFakeAnthropic(t)
	environment := []string{
		"GF_PLUGIN_MODEL_CATALOG=" + modelCatalog(fake.server.URL, false),
		"GF_PLUGIN_ACCESS_MODE=cloud",
		"GF_PLUGIN_ACCESS_INTERNAL_SERVICES=" + testInternalService,
		"ANTHROPIC_SECRET=" + providerSecret,
	}
	for name, value := range env {
		environment = append(environment, name+"="+value)
	}
	logs, raw := &syncBuffer{}, &syncBuffer{}
	process, err := host.LaunchPlugin(platformhost.PluginConfig{
		Binary: binary,
		Env:    environment,
		Logger: hclog.New(&hclog.LoggerOptions{Name: "plugin", Level: hclog.Info, Output: logs, JSONFormat: true}),
		Stderr: raw,
	})
	require.NoError(t, err)
	server := httptest.NewServer(host.Handler(process.RouteClient()))
	t.Cleanup(func() {
		server.Close()
		process.Stop()
	})
	return &pluginProcess{host: host, process: process, server: server, logs: logs, raw: raw, fake: fake}
}

func (p *pluginProcess) url(route string) string {
	return p.server.URL + strings.Replace(RoutePrefix(), "{namespace}", testNamespace, 1) + "/" + route
}

func TestPluginProcess_ServesThroughThePluginProtocol(t *testing.T) {
	p := launchPlugin(t, buildPlugin(t), map[string]string{plugin.EnvVarTarget: "unrelated-startup-target"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	status, message, err := p.process.CheckHealth(ctx)
	require.NoError(t, err)
	assert.Equal(t, "OK", status)
	assert.Equal(t, "ok", message)

	token, err := p.host.ServiceToken(testInternalService, testNamespace)
	require.NoError(t, err)
	checkConfiguredPluginHealth(t, ctx, p.process, token)
	checkPluginV3TokenRefusals(t, ctx, p.host, p.process, false)
	assert.Zero(t, p.fake.requests.Load())
	code, body := do(t, languageRequest(t, ctx, p.url("language-model"), unaryBody, false, accessToken(token)))
	assert.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, "hello")

	metrics, err := p.process.CollectMetrics(ctx)
	require.NoError(t, err)
	assert.Contains(t, string(metrics), `grafana_ai_gateway_access_decisions_total{decision="configured"} 1`)
	assert.NotContains(t, string(metrics), providerSecret)

	assert.Less(t, p.process.Stop(), 2*time.Second)
}

func TestPluginProcess_StartsIdleWithoutSigningKeys(t *testing.T) {
	binary := buildPlugin(t)
	data := manifestdata.LocalManifest().ManifestData
	host, err := platformhost.New(platformhost.Config{Topology: platformhost.TopologyCloud, PluginID: PluginID, Group: data.Group, Version: data.PreferredVersion, Kinds: data.Versions[0].Kinds})
	require.NoError(t, err)
	logs := &syncBuffer{}
	process, err := host.LaunchPlugin(platformhost.PluginConfig{
		Binary:             binary,
		WithoutSigningKeys: true,
		Env:                []string{plugin.EnvVarTarget + "=unrelated-startup-target"},
		Logger:             hclog.New(&hclog.LoggerOptions{Name: "plugin", Level: hclog.Info, Output: logs, JSONFormat: true}),
	})
	require.NoError(t, err)
	server := httptest.NewServer(host.Handler(process.RouteClient()))
	t.Cleanup(func() {
		server.Close()
		process.Stop()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	status, message, err := process.CheckHealth(ctx)
	require.NoError(t, err)
	assert.Equal(t, "OK", status)
	assert.Equal(t, "ok", message)

	token, err := host.ServiceToken(testInternalService, testNamespace)
	require.NoError(t, err)
	health, message, err := process.CheckHealthWithToken(ctx, testNamespace, "Bearer "+token)
	require.Error(t, err)
	assert.Equal(t, codes.Unauthenticated, grpcstatus.Code(err))
	assert.ErrorContains(t, err, "plugin has no authenticator configured to verify the access token")
	assert.NotContains(t, err.Error(), token)
	assert.Empty(t, health)
	assert.Empty(t, message)
	checkPluginV3TokenRefusals(t, ctx, host, process, true)
	route := server.URL + strings.Replace(RoutePrefix(), "{namespace}", testNamespace, 1) + "/language-model"
	code, body := do(t, languageRequest(t, ctx, route, unaryBody, false, accessToken(token)))
	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Contains(t, body, "plugin has no authenticator configured")

	catalog := catalogDocument(t, map[string]any{"anthropic": map[string]any{"type": "anthropic"}}, map[string]any{"anthropic": map[string]any{"create": catalogKey}})
	code, body = sendObject(t, ctx, http.MethodPost, catalogURL(server.URL, ""), token, catalog)
	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Contains(t, body, "admission hook for ModelCatalog failed")
	code, body = sendObject(t, ctx, http.MethodGet, catalogURL(server.URL, "default"), token, "")
	assert.Equal(t, http.StatusNotFound, code, body)
	code, body = sendObject(t, ctx, http.MethodPost, middlewareURL(server.URL, ""), token, middlewareDocument("model-access", "model-access", true, `"modelAccess":{"note":"`+middlewareSentinel+`"}`))
	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Contains(t, body, "admission hook for Middleware failed")

	process.Stop()
	assert.Contains(t, logs.String(), `"event":"plugin_idle"`)
	assert.Contains(t, logs.String(), "no platform signing keys configured: serving no requests")
	assert.NotContains(t, logs.String(), token)
	assert.NotContains(t, logs.String(), "startup_failure")
	assert.NotContains(t, logs.String(), catalogKey)
	assert.NotContains(t, logs.String(), middlewareSentinel)
}

func TestPluginProcess_LogsThroughTheHostProtocol(t *testing.T) {
	binary := buildPlugin(t)
	const (
		traceID      = "4bf92f3577b34da6a3ce929d0e0e4736"
		parentSpanID = "00f067aa0ba902b7"
	)
	for _, tc := range []struct {
		name   string
		env    map[string]string
		traced bool
	}{
		{name: "host tracing configured", env: map[string]string{"GF_INSTANCE_OTLP_ADDRESS": "127.0.0.1:1", "GF_INSTANCE_OTLP_PROPAGATION": "w3c"}, traced: true},
		{name: "no tracing configuration"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := launchPlugin(t, binary, tc.env)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			token, err := p.host.ServiceToken(testInternalService, testNamespace)
			require.NoError(t, err)
			request := languageRequest(t, ctx, p.url("language-model"), unaryBody, false, accessToken(token))
			request.Header.Set("traceparent", "00-"+traceID+"-"+parentSpanID+"-01")
			code, body := do(t, request)
			require.Equal(t, http.StatusOK, code, body)
			p.process.Stop()

			var completed map[string]any
			for _, line := range strings.Split(strings.TrimSpace(p.raw.String()), "\n") {
				var record map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &record), "plugin wrote outside the log protocol: %s", line)
				require.Contains(t, record, "@level", line)
				if record["@message"] == "http request completed" {
					completed = record
				}
			}
			require.NotNil(t, completed)
			assert.Equal(t, "info", completed["@level"])
			assert.Equal(t, "language_model", completed["route"])
			assert.Contains(t, p.logs.String(), `"@message":"http request completed"`)
			assert.Equal(t, traceID, completed["traceID"])
			if tc.traced {
				assert.NotEqual(t, parentSpanID, completed["spanID"], "the host-configured tracer creates the server span")
			} else {
				assert.Equal(t, parentSpanID, completed["spanID"], "without tracing configuration no local span is created")
			}
		})
	}
}
