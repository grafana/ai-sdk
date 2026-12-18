package gateway

import (
	"errors"
	"net/http"
	"strings"

	anthropicmessages "github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	"github.com/grafana/ai-sdk/ai-gateway/internal/host"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	"github.com/grafana/ai-sdk/ai-gateway/openai/responses"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/clientagent"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/manifestdata"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/service"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
)

const (
	routeChatCompletions          = "chat_completions"
	routeAnthropicMessages        = "anthropic_messages"
	routeResponses                = "responses"
	routeConfig                   = "config"
	routeLanguageModel            = "language_model"
	routeCatalogAvailableModels   = "catalog_available_models"
	routeCatalogHealth            = "catalog_health"
	routeCatalogConfig            = "catalog_config"
	routeCatalogLanguageModel     = "catalog_language_model"
	routeCatalogChatCompletions   = "catalog_chat_completions"
	routeCatalogAnthropicMessages = "catalog_anthropic_messages"
	routeCatalogAnthropicModels   = "catalog_anthropic_models"
	routeCatalogResponses         = "catalog_responses"
	routeUnmatched                = "unmatched"
	catalogRoutePrefix            = "/modelcatalogs/{" + catalogNameValue + "}"
)

var errInvalidRoute = errors.New("gateway: invalid route table")

// route registers one adapter operation. Path is relative to [RoutePrefix].
// Every route gets the access decision and request telemetry under its label,
// and refused callers get errors' permission document. A catalog route serves
// the `ModelCatalog` its path names, after the parent check, with catalog
// access. Inference routes declare their inbound protocol.
type route struct {
	method    string
	path      string
	label     string
	handler   http.Handler
	errors    host.ErrorWriter
	catalog   bool
	inference clientagent.Protocol
}

// RoutePrefix returns the path prefix of the plugin's namespaced routes,
// ending in the namespace wildcard.
func RoutePrefix() string {
	data := manifestdata.LocalManifest().ManifestData
	return "/apis/" + data.Group + "/" + data.PreferredVersion + "/namespaces/{namespace}"
}

// productionRoutes is the route table the committed manifest declares. The
// namespace and catalog routes share the discovery and language handlers,
// which serve each caller by its account access.
func productionRoutes(discovery, language, chat, messages, openAIResponses, health, availableModels, anthropicModels http.Handler) []route {
	errorWriter := providerv4.NewHostErrorWriter()
	return []route{
		{method: http.MethodGet, path: "/config", label: routeConfig, handler: discovery, errors: errorWriter},
		{method: http.MethodPost, path: "/language-model", label: routeLanguageModel, handler: languageModelPath(language), errors: errorWriter, inference: clientagent.ProviderWire},
		{method: http.MethodPost, path: chatcompletions.Path, label: routeChatCompletions, handler: chatCompletionsPath(chat), errors: chatcompletions.NewHostErrorWriter(), inference: clientagent.ChatCompletions},
		{method: http.MethodPost, path: responses.Path, label: routeResponses, handler: responsesPath(openAIResponses), errors: responses.NewHostErrorWriter(), inference: clientagent.Responses},
		{method: http.MethodPost, path: anthropicmessages.Path, label: routeAnthropicMessages, handler: messagesPath(messages), errors: anthropicmessages.NewHostErrorWriter(), inference: clientagent.Messages},
		{method: http.MethodPost, path: catalogRoutePrefix + anthropicmessages.Path, label: routeCatalogAnthropicMessages, handler: messagesPath(messages), errors: anthropicmessages.NewHostErrorWriter(), catalog: true, inference: clientagent.Messages},
		{method: http.MethodGet, path: catalogRoutePrefix + anthropicmessages.ModelsPath, label: routeCatalogAnthropicModels, handler: anthropicModels, errors: anthropicmessages.NewHostErrorWriter(), catalog: true},
		{method: http.MethodGet, path: catalogRoutePrefix + "/config", label: routeCatalogConfig, handler: discovery, errors: errorWriter, catalog: true},
		{method: http.MethodPost, path: catalogRoutePrefix + "/language-model", label: routeCatalogLanguageModel, handler: languageModelPath(language), errors: errorWriter, catalog: true, inference: clientagent.ProviderWire},
		{method: http.MethodPost, path: catalogRoutePrefix + "/health", label: routeCatalogHealth, handler: health, errors: catalogHealthErrors{}, catalog: true},
		{method: http.MethodPost, path: catalogRoutePrefix + "/available-models", label: routeCatalogAvailableModels, handler: availableModels, errors: catalogAvailableModelsErrors{}, catalog: true},
		{method: http.MethodPost, path: catalogRoutePrefix + chatcompletions.Path, label: routeCatalogChatCompletions, handler: chatCompletionsPath(chat), errors: chatcompletions.NewHostErrorWriter(), catalog: true, inference: clientagent.ChatCompletions},
		{method: http.MethodPost, path: catalogRoutePrefix + responses.Path, label: routeCatalogResponses, handler: responsesPath(openAIResponses), errors: responses.NewHostErrorWriter(), catalog: true, inference: clientagent.Responses},
	}
}

// newHandler composes the route table. A request that matches no route does
// no access, selection or provider work, and is labeled unmatched.
func newHandler(policy gatewayauth.AccessPolicy, telemetry *service.Telemetry, routes []route) (http.Handler, error) {
	if err := validateRoutes(routes); err != nil {
		return nil, err
	}
	mux, labels, err := registerRoutes(policy, telemetry, routes)
	if err != nil {
		return nil, err
	}
	label := func(request *http.Request) string {
		_, pattern := mux.Handler(request)
		if label, ok := labels[pattern]; ok {
			return label
		}
		return routeUnmatched
	}
	return telemetry.Middleware(label, mux), nil
}

// registerRoutes registers every entry. A pattern the mux refuses, such as one
// that conflicts with another entry, fails as an invalid table.
func registerRoutes(policy gatewayauth.AccessPolicy, telemetry *service.Telemetry, routes []route) (mux *http.ServeMux, labels map[string]string, err error) {
	defer func() {
		if recover() != nil {
			mux, labels, err = nil, nil, errInvalidRoute
		}
	}()
	mux = http.NewServeMux()
	labels = make(map[string]string, len(routes))
	for _, entry := range routes {
		refuse := func(w http.ResponseWriter) { entry.errors.WriteHostError(w, host.ErrorPermission) }
		pattern := entry.method + " " + RoutePrefix() + entry.path
		decide := gatewayauth.Decider(policy.Decide)
		operation := entry.handler
		if entry.catalog {
			decide = policy.DecideCatalog
			if entry.inference != "" {
				operation = clientagent.Middleware(entry.inference, operation)
			}
		}
		handler := gatewayauth.AccessMiddleware(decide, refuse, telemetry.ObserveAccess, operation)
		if entry.catalog {
			handler = parentCatalog(entry.errors, handler)
		}
		mux.Handle(pattern, handler)
		labels[pattern] = entry.label
		if entry.method == http.MethodGet {
			mux.HandleFunc(http.MethodHead+" "+RoutePrefix()+entry.path, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Allow", http.MethodGet)
				w.WriteHeader(http.StatusMethodNotAllowed)
			})
		}
	}
	return mux, labels, nil
}

func validateRoutes(routes []route) error {
	seen := make(map[string]struct{}, len(routes))
	for _, entry := range routes {
		if entry.method == "" || entry.method == http.MethodHead || !strings.HasPrefix(entry.path, "/") || strings.HasSuffix(entry.path, "/") || entry.label == "" || entry.label == routeUnmatched || entry.handler == nil || entry.errors == nil {
			return errInvalidRoute
		}
		key := entry.method + " " + entry.path
		if _, duplicate := seen[key]; duplicate {
			return errInvalidRoute
		}
		seen[key] = struct{}{}
	}
	return nil
}

func languageModelPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		cloned := request.Clone(request.Context())
		cloned.URL.Path = providerv4.LanguageModelPath
		cloned.URL.RawPath = ""
		next.ServeHTTP(w, cloned)
	})
}

func chatCompletionsPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		cloned := request.Clone(request.Context())
		cloned.URL.Path = chatcompletions.Path
		cloned.URL.RawPath = ""
		next.ServeHTTP(w, cloned)
	})
}

func messagesPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		cloned := request.Clone(request.Context())
		cloned.URL.Path = anthropicmessages.Path
		cloned.URL.RawPath = ""
		next.ServeHTTP(w, cloned)
	})
}

func responsesPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		cloned := request.Clone(request.Context())
		cloned.URL.Path = responses.Path
		cloned.URL.RawPath = ""
		next.ServeHTTP(w, cloned)
	})
}
