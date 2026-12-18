package gateway

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/service"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
)

func newTestTelemetry(t *testing.T) *service.Telemetry {
	t.Helper()
	telemetry, err := service.NewTelemetry(slog.New(slog.DiscardHandler), service.TelemetryOptions{Registerer: prometheus.NewRegistry()})
	require.NoError(t, err)
	return telemetry
}

func TestNewHandler_RejectsInvalidRouteTables(t *testing.T) {
	valid := route{method: http.MethodPost, path: "/extra", label: "extra", handler: http.NotFoundHandler(), errors: providerv4.NewHostErrorWriter()}
	for _, tc := range []struct {
		name   string
		mutate func(*route)
	}{
		{"empty method", func(r *route) { r.method = "" }},
		{"HEAD method", func(r *route) { r.method = http.MethodHead }},
		{"relative path", func(r *route) { r.path = "extra" }},
		{"subtree path", func(r *route) { r.path = "/extra/" }},
		{"malformed pattern", func(r *route) { r.path = "/{" }},
		{"empty label", func(r *route) { r.label = "" }},
		{"unmatched label", func(r *route) { r.label = routeUnmatched }},
		{"nil handler", func(r *route) { r.handler = nil }},
		{"nil writer", func(r *route) { r.errors = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := valid
			tc.mutate(&entry)
			_, err := newHandler(gatewayauth.AccessPolicy{Mode: gatewayauth.AccessModeSelfHosted}, newTestTelemetry(t), []route{entry})
			require.ErrorIs(t, err, errInvalidRoute)
		})
	}
	t.Run("duplicate method and path", func(t *testing.T) {
		duplicate := valid
		duplicate.label = "other"
		_, err := newHandler(gatewayauth.AccessPolicy{Mode: gatewayauth.AccessModeSelfHosted}, newTestTelemetry(t), []route{valid, duplicate})
		require.ErrorIs(t, err, errInvalidRoute)
	})
	t.Run("conflicting wildcard patterns", func(t *testing.T) {
		first, second := valid, valid
		first.path, second.path, second.label = "/a/{x}", "/{y}/b", "other"
		_, err := newHandler(gatewayauth.AccessPolicy{Mode: gatewayauth.AccessModeSelfHosted}, newTestTelemetry(t), []route{first, second})
		require.ErrorIs(t, err, errInvalidRoute)
	})
	t.Run("same path with another method", func(t *testing.T) {
		other := valid
		other.method = http.MethodGet
		_, err := newHandler(gatewayauth.AccessPolicy{Mode: gatewayauth.AccessModeSelfHosted}, newTestTelemetry(t), []route{valid, other})
		require.NoError(t, err)
	})
}

func TestProductionRoutes_MatchTheManifest(t *testing.T) {
	data := manifestdata.LocalManifest().ManifestData
	require.Len(t, data.Versions, 1)
	declared := map[string]struct{}{}
	for path, props := range data.Versions[0].OpenAPI.Paths {
		for method, operation := range map[string]*spec3.Operation{
			http.MethodGet:     props.Get,
			http.MethodPut:     props.Put,
			http.MethodPost:    props.Post,
			http.MethodDelete:  props.Delete,
			http.MethodOptions: props.Options,
			http.MethodHead:    props.Head,
			http.MethodPatch:   props.Patch,
			http.MethodTrace:   props.Trace,
		} {
			if operation != nil {
				declared[method+" "+path] = struct{}{}
				if path == "/namespaces/{namespace}"+codingAgentKeysPath {
					assert.Equal(t, "modelcatalogs", operation.Extensions["x-grafana-declared-authz-resource"])
					assert.Equal(t, "messages", operation.Extensions["x-grafana-declared-authz-subresource"])
					assert.Equal(t, "get", operation.Extensions["x-grafana-declared-authz-verb"])
				}
			}
		}
	}
	routed := map[string]struct{}{}
	labels := map[string]string{}
	routes := productionRoutes(http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler(), http.NotFoundHandler())
	for _, entry := range append(routes, codingAgentKeyRoutes(http.NotFoundHandler())...) {
		routed[entry.method+" /namespaces/{namespace}"+entry.path] = struct{}{}
		labels[entry.method+" "+entry.path] = entry.label
		assert.Equal(t, strings.HasPrefix(entry.path, "/modelcatalogs/"), entry.catalog, entry.path)
	}
	assert.Equal(t, declared, routed)
	assert.Equal(t, map[string]struct{}{
		"GET /namespaces/{namespace}/coding-agent-keys":                         {},
		"POST /namespaces/{namespace}/coding-agent-keys":                        {},
		"DELETE /namespaces/{namespace}/coding-agent-keys":                      {},
		"GET /namespaces/{namespace}/config":                                    {},
		"POST /namespaces/{namespace}/language-model":                           {},
		"POST /namespaces/{namespace}/v1/chat/completions":                      {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/v1/messages":         {},
		"GET /namespaces/{namespace}/modelcatalogs/{name}/v1/models":            {},
		"POST /namespaces/{namespace}/v1/messages":                              {},
		"GET /namespaces/{namespace}/modelcatalogs/{name}/config":               {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/language-model":      {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/health":              {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/available-models":    {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/v1/chat/completions": {},
		"POST /namespaces/{namespace}/v1/responses":                             {},
		"POST /namespaces/{namespace}/modelcatalogs/{name}/v1/responses":        {},
	}, routed)
	assert.Equal(t, map[string]string{
		"GET /coding-agent-keys":                         "coding_agent_keys",
		"POST /coding-agent-keys":                        "coding_agent_keys",
		"DELETE /coding-agent-keys":                      "coding_agent_keys",
		"GET /config":                                    "config",
		"POST /language-model":                           "language_model",
		"POST /v1/chat/completions":                      "chat_completions",
		"POST /modelcatalogs/{name}/v1/messages":         "catalog_anthropic_messages",
		"GET /modelcatalogs/{name}/v1/models":            "catalog_anthropic_models",
		"POST /v1/messages":                              "anthropic_messages",
		"GET /modelcatalogs/{name}/config":               "catalog_config",
		"POST /modelcatalogs/{name}/language-model":      "catalog_language_model",
		"POST /modelcatalogs/{name}/health":              "catalog_health",
		"POST /modelcatalogs/{name}/available-models":    "catalog_available_models",
		"POST /modelcatalogs/{name}/v1/chat/completions": "catalog_chat_completions",
		"POST /v1/responses":                             "responses",
		"POST /modelcatalogs/{name}/v1/responses":        "catalog_responses",
	}, labels)
}
