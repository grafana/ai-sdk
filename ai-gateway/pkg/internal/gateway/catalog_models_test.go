package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	anthropicmessages "github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/service"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

// claudeCodeDiscoveryTimeout is how long Claude Code waits for GET /v1/models
// by default.
const claudeCodeDiscoveryTimeout = 3 * time.Second

const (
	anthropicModelsPermissionDocument = `{"type":"error","error":{"type":"permission_error","message":"permission denied"}}`
	anthropicModelsInvalidDocument    = `{"type":"error","error":{"type":"invalid_request_error","message":"invalid or unsupported request"}}`
	teamModelsDocument                = `{"data":[` +
		`{"id":"team","type":"model","display_name":"team","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null},` +
		`{"id":"team-model","type":"model","display_name":"Team model","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null}` +
		`],"first_id":"team","has_more":false,"last_id":"team-model"}`
)

func anthropicModelsRequest(t *testing.T, url string, auth credential) *http.Request {
	t.Helper()
	request := discoveryRequest(t, url, auth)
	request.Header.Set("anthropic-version", "2023-06-01")
	return request
}

// doWithoutRedirects sends request and reports a redirect instead of
// following it, as Claude Code treats one as a failed discovery.
func doWithoutRedirects(t *testing.T, request *http.Request) (*http.Response, string) {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response, string(body)
}

func modelIDs(t *testing.T, body string) []string {
	t.Helper()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	ids := []string{}
	for _, model := range list.Data {
		ids = append(ids, model.ID)
	}
	return ids
}

func TestCatalogAnthropicModels_ThroughPlatformHost(t *testing.T) {
	for _, topology := range []platformhost.Topology{platformhost.TopologyCloud, platformhost.TopologySelfHosted} {
		t.Run(string(topology), func(t *testing.T) {
			h := newHarness(t, topology)
			native := newFakeAnthropic(t)
			useNativeAnthropic(t, native)
			h.createTeamCatalog(t)
			allowed := map[string]credential{
				"user":            session(h.host.AddSession(types.TypeUser, "u1", testNamespace)),
				"service account": bearer(h.host.AddServiceAccount("sa1", testNamespace)),
			}
			if topology == platformhost.TopologyCloud {
				allowed["access policy alone"] = accessToken(h.serviceToken(t, "svc-b"))
			}
			for name, auth := range allowed {
				t.Run(name, func(t *testing.T) {
					response, body := doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models")+"?limit=1000", auth))
					require.Equal(t, http.StatusOK, response.StatusCode, body)
					assert.Equal(t, "application/json", response.Header.Get("Content-Type"))
					assert.Equal(t, "no-store", response.Header.Get("Cache-Control"))
					assert.Empty(t, response.Header.Get("Location"))
					assert.JSONEq(t, teamModelsDocument, body)
					assert.NotContains(t, body, routeCatalogKey)
				})
			}

			t.Run("OpenAI SDK with service account", func(t *testing.T) {
				token := h.host.AddServiceAccount("openai-models", testNamespace)
				client := openai.NewClient(option.WithBaseURL(h.catalogURL("v1/")), option.WithAPIKey(token), option.WithUnsafeAllowHTTP(), option.WithMaxRetries(0))
				page, err := client.Models.List(t.Context())
				require.NoError(t, err)
				require.Len(t, page.Data, 2)
				assert.Equal(t, []string{"team", "team-model"}, []string{page.Data[0].ID, page.Data[1].ID})
				for _, model := range page.Data {
					assert.Equal(t, "model", string(model.Object))
					assert.Equal(t, "grafana-ai-gateway", model.OwnedBy)
					assert.Zero(t, model.Created)
				}
			})

			user := allowed["user"]
			t.Run("limit and cursors", func(t *testing.T) {
				response, body := doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models")+"?limit=1", user))
				require.Equal(t, http.StatusOK, response.StatusCode, body)
				assert.Equal(t, []string{"team"}, modelIDs(t, body))
				assert.Contains(t, body, `"has_more":true`)
				assert.Contains(t, body, `"last_id":"team"`)
				response, body = doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models")+"?limit=1&after_id=team", user))
				require.Equal(t, http.StatusOK, response.StatusCode, body)
				assert.Equal(t, []string{"team-model"}, modelIDs(t, body))
				assert.Contains(t, body, `"has_more":false`)
				response, body = doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models")+"?limit=0", user))
				assert.Equal(t, http.StatusBadRequest, response.StatusCode)
				assert.Equal(t, "no-store", response.Header.Get("Cache-Control"))
				assert.JSONEq(t, anthropicModelsInvalidDocument, body)
			})
			t.Run("a trailing slash is another path, not a redirect", func(t *testing.T) {
				response, _ := doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models/"), user))
				assert.Equal(t, http.StatusNotFound, response.StatusCode)
				assert.Empty(t, response.Header.Get("Location"))
			})
			t.Run("anonymous caller", func(t *testing.T) {
				anonymous := session(h.host.AddSession(types.TypeAnonymous, "anon", testNamespace))
				url := h.catalogURL("v1/models") + "?limit=1000"
				for _, request := range []*http.Request{
					anthropicModelsRequest(t, url, anonymous),
					discoveryRequest(t, url, anonymous),
				} {
					response, body := doWithoutRedirects(t, request)
					assert.Equal(t, http.StatusForbidden, response.StatusCode)
					assert.JSONEq(t, anthropicModelsPermissionDocument, body)
				}
			})
			t.Run("missing catalog and wrong method", func(t *testing.T) {
				response, _ := doWithoutRedirects(t, anthropicModelsRequest(t, h.url("modelcatalogs/missing/v1/models"), user))
				assert.Equal(t, http.StatusNotFound, response.StatusCode, "the platform answers for a missing catalog")
				head, err := http.NewRequest(http.MethodHead, h.catalogURL("v1/models"), nil)
				require.NoError(t, err)
				user(head)
				response, _ = doWithoutRedirects(t, head)
				assert.Equal(t, http.StatusMethodNotAllowed, response.StatusCode)
				assert.Equal(t, http.MethodGet, response.Header.Get("Allow"))
			})
			t.Run("not served for the namespace", func(t *testing.T) {
				response, _ := doWithoutRedirects(t, anthropicModelsRequest(t, h.url("v1/models"), user))
				assert.Equal(t, http.StatusNotFound, response.StatusCode)
			})
			assert.Zero(t, native.requests.Load(), "listing a catalog's models calls no provider")
			assert.Zero(t, h.anthropic.requests.Load())
			assert.Contains(t, h.logs.String(), `"route":"catalog_anthropic_models"`)
			assert.NotContains(t, h.logs.String(), routeCatalogKey)
		})
	}
}

func TestCatalogAnthropicModels_EmptyCatalog(t *testing.T) {
	h := newHarness(t, platformhost.TopologyCloud)
	useNativeAnthropic(t, newFakeAnthropic(t))
	user := session(h.host.AddSession(types.TypeUser, "u1", testNamespace))
	status, body := sendObject(t, t.Context(), http.MethodPost, catalogURL(h.server.URL, ""), h.serviceToken(t, testInternalService),
		`{"metadata":{"name":"team"},"spec":{"providers":{"claude":{"type":"anthropic"}},"models":{}},"secure":{"claude":{"create":"`+routeCatalogKey+`"}}}`)
	require.Equal(t, http.StatusCreated, status, body)
	response, body := doWithoutRedirects(t, anthropicModelsRequest(t, h.catalogURL("v1/models")+"?limit=1000", user))
	require.Equal(t, http.StatusOK, response.StatusCode, body)
	assert.Equal(t, `{"data":[],"first_id":null,"has_more":false,"last_id":null}`, body)

	response, body = doWithoutRedirects(t, discoveryRequest(t, h.catalogURL("v1/models"), user))
	require.Equal(t, http.StatusOK, response.StatusCode, body)
	assert.JSONEq(t, `{"object":"list","data":[]}`, body)
}

func TestCatalogAnthropicModels_ParentAndConfiguration(t *testing.T) {
	transport := roundTrip(func(*http.Request) (*http.Response, error) {
		require.FailNow(t, "listing configured models reached a provider")
		return nil, http.ErrNotSupported
	})
	models, err := anthropicmessages.NewModels(service.NewStackCatalogLister(transport, outbound.CustomEndpoints{}))
	require.NoError(t, err)
	notFound := http.NotFoundHandler()
	handler, err := newHandler(gatewayauth.AccessPolicy{}, newTestTelemetry(t), productionRoutes(notFound, notFound, notFound, notFound, notFound, notFound, notFound, models))
	require.NoError(t, err)
	for _, tc := range []struct {
		name   string
		parent []byte
		keys   resource.DecryptedSecureValues
		status int
	}{
		{"absent parent", nil, nil, http.StatusInternalServerError},
		{"wrong parent", testCatalogParent(t, func(object map[string]any) { object["kind"] = "Middleware" }), nil, http.StatusInternalServerError},
		{"missing key", testCatalogParent(t, nil), nil, http.StatusFailedDependency},
		{"custom endpoint", testCatalogParent(t, func(object map[string]any) {
			object["spec"].(map[string]any)["providers"] = map[string]any{"claude": map[string]any{"type": "anthropic", "baseURL": "https://example.invalid"}}
		}), resource.DecryptedSecureValues{"claude": "secret-key"}, http.StatusFailedDependency},
		{"valid", testCatalogParent(t, nil), resource.DecryptedSecureValues{"claude": "secret-key"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := testCatalogInfo(tc.parent)
			info.DecryptedSecureValues = tc.keys
			request := callerRequest(bodyBYOKCaller, http.MethodGet, "/modelcatalogs/"+testCatalogName+"/v1/models?limit=1000", nil)
			request = request.WithContext(resource.WithRouteRequestInfo(request.Context(), info))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assert.Equal(t, tc.status, response.Code, response.Body.String())
			assert.NotContains(t, response.Body.String(), "secret-key")
			assert.NotContains(t, response.Body.String(), "example.invalid")
			if tc.status == http.StatusOK {
				assert.Equal(t, []string{"balanced"}, modelIDs(t, response.Body.String()))
			} else {
				assert.Contains(t, response.Body.String(), `"type":"error"`)
			}
		})
	}
}

func TestCatalogAnthropicModels_AnswersWithinClaudeCodesTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var listings int
		transport := roundTrip(func(request *http.Request) (*http.Response, error) {
			listings++
			<-request.Context().Done()
			return nil, request.Context().Err()
		})
		models, err := anthropicmessages.NewModels(service.NewStackCatalogLister(transport, outbound.CustomEndpoints{}))
		require.NoError(t, err)
		notFound := http.NotFoundHandler()
		handler, err := newHandler(gatewayauth.AccessPolicy{}, newTestTelemetry(t), productionRoutes(notFound, notFound, notFound, notFound, notFound, notFound, notFound, models))
		require.NoError(t, err)
		parent := testCatalogParent(t, func(object map[string]any) {
			object["spec"].(map[string]any)["providers"].(map[string]any)["claude"].(map[string]any)["serveAllModels"] = true
		})
		info := testCatalogInfo(parent)
		request := callerRequest(bodyBYOKCaller, http.MethodGet, "/modelcatalogs/"+testCatalogName+"/v1/models?limit=1000", nil)
		request.Header.Set("Anthropic-Version", "2023-06-01")
		request = request.WithContext(resource.WithRouteRequestInfo(request.Context(), info))
		response := httptest.NewRecorder()

		started := time.Now()
		handler.ServeHTTP(response, request)

		assert.Less(t, time.Since(started), claudeCodeDiscoveryTimeout, "a provider that never answers must not hold the response past Claude Code's timeout")
		assert.Equal(t, 1, listings, "the unavailable provider was asked once")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, []string{"balanced"}, modelIDs(t, response.Body.String()), "configured models are returned without the inventory")
	})
}
