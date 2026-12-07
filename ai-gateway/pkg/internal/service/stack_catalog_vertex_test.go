package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
)

func savedVertexStack(t *testing.T, email string) StackCatalog {
	t.Helper()
	var sdkKey map[string]string
	require.NoError(t, json.Unmarshal([]byte(vertexFixtureKey(t, email)), &sdkKey))
	wire, err := json.Marshal(map[string]string{"clientEmail": email, "privateKey": sdkKey["private_key"]})
	require.NoError(t, err)
	stack := testStackCatalog()
	stack.Spec.Providers["claude"] = v1alpha1.Provider{Type: "vertex", Project: new("saved-project"), Location: new("global"), ServeAllModels: new(true)}
	stack.Spec.Providers["gpt"] = v1alpha1.Provider{Type: "anthropic"}
	for id, route := range stack.Spec.Models {
		if route.Primary.Provider == "claude" {
			route.Primary.Publisher = new("anthropic")
			stack.Spec.Models[id] = route
		}
	}
	stack.Keys["claude"] = resource.RawSecureValue(wire)
	return stack
}

func TestSelectStackCatalog_VertexQualifiedSelectorAndExplicitFallback(t *testing.T) {
	stack := savedVertexStack(t, "vertex-qualified@example.invalid")
	vertex := stack.Spec.Providers["claude"]
	vertex.ModelBlocklist = []string{"anthropic/claude-sonnet-4-5@20250929"}
	stack.Spec.Providers["claude"] = vertex
	builds := &stackBuilds{}
	for _, name := range []string{"claude/anthropic/claude-sonnet-4-5", "claude/claude-sonnet-4-5", "claude/google/gemini-3", "claude/Anthropic/claude-sonnet-4-5", "claude/anthropic/", "claude/anthropic/other/model"} {
		_, err := selectStackCatalog(stack, name, nil, outbound.CustomEndpoints{}, builds.build)
		require.ErrorIs(t, err, catalog.ErrUnknownModel)
	}
	_, err := selectStackCatalog(stack, "default", stackGateway(`{"models":["claude/anthropic/claude-sonnet-4-5"]}`), outbound.CustomEndpoints{}, builds.build)
	require.ErrorIs(t, err, execution.ErrUnknownFallbackModel)
	assert.Empty(t, builds.built)
	const allowed = "claude/anthropic/claude-sonnet-4-5@20250505"
	selected, err := selectStackCatalog(stack, allowed, nil, outbound.CustomEndpoints{}, builds.build)
	require.NoError(t, err)
	assert.Equal(t, allowed, selected.ID)
	assert.Equal(t, []string{"claude/claude-sonnet-4-5@20250505"}, builds.built)

	model := stack.Spec.Models["balanced"]
	model.Aliases = append(model.Aliases, "claude/google/listed-alias", "claude/legacy-listed-alias")
	stack.Spec.Models["balanced"] = model
	for _, alias := range []string{"claude/google/listed-alias", "claude/legacy-listed-alias"} {
		selected, err := selectStackCatalog(stack, alias, nil, outbound.CustomEndpoints{}, builds.build)
		require.NoError(t, err)
		assert.Equal(t, "balanced", selected.ID)
	}
}

func TestCatalogVertex_DisabledDiscoveryDoesNotProbe(t *testing.T) {
	stack := savedVertexStack(t, "unprobed-vertex@example.invalid")
	vertex := stack.Spec.Providers["claude"]
	vertex.ServeAllModels = new(false)
	stack.Spec.Providers["claude"] = vertex
	delete(stack.Spec.Providers, "gpt")
	delete(stack.Keys, "gpt")
	delete(stack.Spec.Models, "fast")
	balanced := stack.Spec.Models["balanced"]
	balanced.Fallback = nil
	stack.Spec.Models["balanced"] = balanced
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Error("disabled Vertex discovery must not send a request")
		return nil, context.Canceled
	})
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	lister := NewStackCatalogLister(transport, outbound.CustomEndpoints{})
	models, err := lister.ListModels(WithStackCatalog(ctx, stack))
	require.NoError(t, err)
	require.Len(t, models, 2)
	assert.Equal(t, "balanced", models[0].ID)
	assert.Equal(t, "vertex", models[0].Candidates[0].Provider)
}

func TestCatalogVertex_WriterInventoryMatchesInvocationAndBlocklist(t *testing.T) {
	for _, tc := range []struct {
		name, slug, native, firstBlock string
		firstBlockRejects              bool
	}{
		{name: "unfamiliar bare ID", slug: "claude-test-future", native: "claude-test-future", firstBlock: "claude-test-future@latest"},
		{name: "known alias", slug: "claude-haiku-4-5", native: "claude-haiku-4-5@20251001", firstBlock: "claude-haiku-4-5", firstBlockRejects: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, "picker-wire@example.invalid")
			var tokenCalls, listCalls, modelCalls int
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch {
				case req.URL.Host == "oauth2.googleapis.com":
					tokenCalls++
					return listingResponse(200, `{"access_token":"test-picker-wire","token_type":"Bearer"}`), nil
				case req.Method == http.MethodGet:
					listCalls++
					vertexTestListRequest(t, req, "test-picker-wire", "")
					return listingResponse(200, `{"publisherModels":[{"name":"`+vertexPublisherPrefix+tc.slug+`","versionId":"42"}]}`), nil
				default:
					modelCalls++
					assert.Equal(t, http.MethodPost, req.Method)
					assert.Equal(t, "aiplatform.googleapis.com", req.URL.Host)
					assert.Equal(t, "/v1/projects/saved-project/locations/global/publishers/anthropic/models/"+tc.native+":rawPredict", req.URL.Path)
					resp := listingResponse(200, `{"id":"test","type":"message","role":"assistant","model":"`+tc.native+`","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
					resp.Header = http.Header{"Content-Type": {"application/json"}}
					return resp, nil
				}
			})
			ctx := callerContext(t, gatewayauth.CatalogAccounts)
			out, err := NewCatalogHealthChecker(transport, outbound.CustomEndpoints{}).AvailableModels(ctx, "stack", stack, "claude")
			require.NoError(t, err)
			require.Equal(t, CatalogProviderModels{Status: ListingOK, ModelIDs: []string{tc.native}}, out)
			assert.Equal(t, 1, tokenCalls)
			assert.Equal(t, 1, listCalls)
			assert.Zero(t, modelCalls, "listing does not invoke a model")

			id := out.ModelIDs[0]
			client := &http.Client{Transport: transport}
			model, err := SelectStackCatalog(ctx, stack, "claude/anthropic/"+id, nil, StackCatalogOptions{Client: client})
			require.NoError(t, err)
			_, err = model.Model.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("fixture")}, MaxOutputTokens: new(16)})
			require.NoError(t, err)
			assert.Equal(t, 1, modelCalls)

			vertex := stack.Spec.Providers["claude"]
			vertex.ModelBlocklist = []string{"anthropic/" + tc.firstBlock}
			stack.Spec.Providers["claude"] = vertex
			_, err = SelectStackCatalog(ctx, stack, "claude/anthropic/"+id, nil, StackCatalogOptions{Client: client})
			if tc.firstBlockRejects {
				assert.ErrorIs(t, err, catalog.ErrUnknownModel)
			} else {
				assert.NoError(t, err, "explicit latest does not block the bare ID")
			}
			vertex.ModelBlocklist = []string{"anthropic/" + id}
			stack.Spec.Providers["claude"] = vertex
			_, err = SelectStackCatalog(ctx, stack, "claude/anthropic/"+tc.slug, nil, StackCatalogOptions{Client: client})
			assert.ErrorIs(t, err, catalog.ErrUnknownModel, "blocking an offered ID blocks the corresponding request")
			assert.Equal(t, 2, tokenCalls)
			assert.Equal(t, 1, modelCalls)
		})
	}
}

func TestCatalogVertex_WriterActionsShareAdmission(t *testing.T) {
	stack := savedVertexStack(t, "busy-vertex@example.invalid")
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("busy writer action made a provider request")
		return nil, context.Canceled
	})
	checker := NewCatalogHealthChecker(transport, outbound.CustomEndpoints{})
	id := healthCatalogID{namespace: "stack", name: stack.Name}
	require.True(t, checker.admit(id))
	defer checker.release(id)
	_, err := checker.Check(ctx, "stack", stack)
	require.ErrorIs(t, err, ErrCatalogHealthBusy)
	_, err = checker.AvailableModels(ctx, "stack", stack, "claude")
	require.ErrorIs(t, err, ErrCatalogHealthBusy)
}

func TestCatalogVertex_DiscoveryLeavesSlotsForSupportedProviders(t *testing.T) {
	stack := savedVertexStack(t, "unprobed-vertex@example.invalid")
	vertex := stack.Spec.Providers["claude"]
	vertex.Location = new("unmapped-region")
	stack.Spec.Providers["claude"] = vertex
	direct := stack.Spec.Providers["gpt"]
	direct.ServeAllModels = new(true)
	stack.Spec.Providers["gpt"] = direct
	for i := range healthMaxProviders {
		name := fmt.Sprintf("a-vertex-%02d", i)
		stack.Spec.Providers[name] = stack.Spec.Providers["claude"]
		stack.Keys[name] = stack.Keys["claude"]
	}
	const operatorKey = "operator-gpt-key"
	var savedCalls, operatorCalls atomic.Int32
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "api.anthropic.com", r.URL.Host)
		switch r.Header.Get("X-Api-Key") {
		case "gpt-catalog-key":
			savedCalls.Add(1)
			return discoveryListingResponse(`{"data":[{"id":"org/saved"}],"has_more":false}`), nil
		case operatorKey:
			operatorCalls.Add(1)
			return discoveryListingResponse(`{"data":[{"id":"org/operator"}],"has_more":false}`), nil
		default:
			t.Error("unexpected discovery credential")
			return nil, context.Canceled
		}
	})
	lister := NewStackCatalogLister(transport, outbound.CustomEndpoints{})
	stack.ResourceVersion = "startup"
	ctx := callerContext(t, gatewayauth.CatalogAccounts)
	configured, err := lister.ListModels(WithStackCatalog(ctx, stack))
	require.NoError(t, err)
	require.Len(t, configured, 4)
	assert.Equal(t, "gpt/org/saved", configured[3].ID)
	assert.Equal(t, catalog.VertexPublisherAnthropic, configured[0].Candidates[0].Publisher)

	caller, ok := gatewayauth.CallerFromContext(ctx)
	require.True(t, ok)
	id := healthCatalogID{namespace: caller.Namespace, name: stack.Name}
	require.True(t, lister.listings.checker.admit(id))
	defer lister.listings.checker.release(id)
	for i := 1; i < healthMaxRuns; i++ {
		held := healthCatalogID{namespace: caller.Namespace, name: fmt.Sprintf("held-%d", i)}
		require.True(t, lister.listings.checker.admit(held))
		defer lister.listings.checker.release(held)
	}
	operator, err := BuildCatalog(ctx, config.File{Providers: map[string]config.Provider{"gpt": {Type: "anthropic", ServeAllModels: true}}},
		map[string]config.ResolvedProvider{"gpt": {Type: "anthropic", APIKey: operatorKey}}, nil, ConfiguredIdentity)
	require.NoError(t, err)
	operatorModels, err := operator.DiscoveryLister(transport).ListModels(ctx)
	require.NoError(t, err)
	require.Len(t, operatorModels, 1)
	assert.Equal(t, "gpt/org/operator", operatorModels[0].ID)

	cached, err := lister.ListModels(WithStackCatalog(ctx, stack))
	require.NoError(t, err)
	assert.Equal(t, configured, cached)
	assert.EqualValues(t, 1, savedCalls.Load())
	assert.EqualValues(t, 1, operatorCalls.Load())
}

func TestSelectStackCatalog_VertexFailuresAndFallback(t *testing.T) {
	const issuer = "saved-secret-issuer@example.invalid"
	const oauthDetail = "oauth-only-assertion-marker"
	const bearer = "saved-vertex-secret-bearer"
	for _, tc := range []struct {
		name                   string
		local, missing         bool
		invalidPublisher       bool
		reject, filter         bool
		fallback, stream       bool
		postCommit             bool
		echoKeyFields          bool
		status                 int
		exchanges, models, alt int32
	}{
		{name: "local malformed 424", local: true, status: 424},
		{name: "local missing 424", missing: true, status: 424},
		{name: "stored unsupported publisher 424", invalidPublisher: true, status: 424},
		{name: "local malformed filtered out", local: true, filter: true, fallback: true, status: 200, alt: 1},
		{name: "remote rejection 502", reject: true, status: 502, exchanges: 1},
		{name: "remote rejection SSE setup 502", reject: true, stream: true, status: 502, exchanges: 1},
		{name: "remote rejection falls back", reject: true, fallback: true, status: 200, exchanges: 1, alt: 1},
		{name: "remote rejection SSE falls back", reject: true, fallback: true, stream: true, status: 200, exchanges: 1, alt: 1},
		{name: "unmarked native inference 400 remains distinct", fallback: true, status: 424, exchanges: 1, models: 1},
		{name: "parsed saved fields in native error summary", echoKeyFields: true, status: 424, exchanges: 1, models: 1},
		{name: "post-commit native stream error cannot fall back", fallback: true, stream: true, postCommit: true, status: 200, exchanges: 1, models: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := savedVertexStack(t, issuer)
			var credential map[string]string
			if tc.echoKeyFields {
				require.NoError(t, json.Unmarshal([]byte(stack.Keys["claude"]), &credential))
			}
			if tc.local {
				stack.Keys["claude"] = "malformed-vertex-credential-sentinel"
			}
			if tc.missing {
				delete(stack.Keys, "claude")
			}
			if !tc.fallback {
				m := stack.Spec.Models["balanced"]
				m.Fallback = nil
				if tc.invalidPublisher {
					m.Primary.Publisher = new("invalid-publisher-sentinel")
				}
				stack.Spec.Models["balanced"] = m
			}
			var exchanges, models, alt atomic.Int32
			response := func(r *http.Request, status int, contentType, body string) *http.Response {
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
			}
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "oauth2.googleapis.com":
					exchanges.Add(1)
					if tc.reject {
						return response(r, 401, "application/json", `{"error":"invalid_grant","error_description":"`+oauthDetail+` `+issuer+` `+bearer+`"}`), nil
					}
					return response(r, 200, "application/json", `{"access_token":"`+bearer+`","token_type":"Bearer","expires_in":3600}`), nil
				case "aiplatform.googleapis.com":
					models.Add(1)
					assert.True(t, r.Header.Get("Authorization") == "Bearer "+bearer, "Vertex must use the token from its own exchange")
					if tc.postCommit {
						open, _, _ := strings.Cut(seamAnthropicStream, "event: message_delta")
						return response(r, 200, "text/event-stream", open+"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"native inference refused\"}}\n\n"), nil
					}
					message := "native inference refused"
					if tc.echoKeyFields {
						message += ": account " + credential["clientEmail"] + "; key " + credential["privateKey"] + "; retain other details"
					}
					encoded, err := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "invalid_request_error", "message": message}})
					if err != nil {
						return nil, err
					}
					return response(r, 400, "application/json", string(encoded)), nil
				case "api.anthropic.com":
					alt.Add(1)
					assert.Equal(t, "gpt-catalog-key", r.Header.Get("X-Api-Key"))
					if tc.stream {
						return response(r, 200, "text/event-stream", seamAnthropicStream), nil
					}
					return response(r, 200, "application/json", `{"id":"backup","type":"message","role":"assistant","model":"backup-native","content":[{"type":"text","text":"backup success"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), nil
				default:
					t.Error("unexpected provider request")
					return response(r, 500, "application/json", `{}`), nil
				}
			})}
			observed := newObservedRuntime(t, stackSelector(stack, client))
			wire, err := providerv4.New(observed.runtime)
			require.NoError(t, err)
			ctx := callerContext(t, gatewayauth.CatalogAccounts)
			body := `{"prompt":[{"role":"user","content":[{"type":"text","text":"hello"}]}],"maxOutputTokens":16}`
			if tc.filter {
				body = strings.TrimSuffix(body, `}`) + `,"providerOptions":{"gateway":{"only":["anthropic"]}}}`
			}
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, providerv4.LanguageModelPath, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(providerv4.HeaderModelID, "default")
			request.Header.Set(providerv4.HeaderSpecificationVersion, "4")
			request.Header.Set(providerv4.HeaderStreaming, strconv.FormatBool(tc.stream))
			written := httptest.NewRecorder()
			wire.ServeHTTP(written, request)
			public := written.Body.String()
			require.Equal(t, tc.status, written.Code, public)
			assert.Equal(t, tc.exchanges, exchanges.Load())
			assert.Equal(t, tc.models, models.Load())
			assert.Equal(t, tc.alt, alt.Load())
			if tc.reject {
				assert.Contains(t, public, "upstream token exchange failed")
				if tc.fallback {
					views := responseOverviews(t, public)
					require.NotEmpty(t, views)
					attempts := views[len(views)-1].Attempts
					require.Len(t, attempts, 2)
					assert.Equal(t, "vertex", attempts[0].Provider)
					assert.Equal(t, catalog.VertexPublisherAnthropic, attempts[0].Publisher)
					assert.Equal(t, "claude", attempts[0].ProviderInstance)
					assert.Equal(t, "claude-sonnet", attempts[0].ModelID)
					assert.Empty(t, attempts[1].Publisher)
					assert.Equal(t, fallback.AttemptFailed, attempts[0].Outcome)
					assert.Equal(t, "gpt", attempts[1].ProviderInstance)
					assert.Equal(t, fallback.AttemptSelected, attempts[1].Outcome)
				}
			}
			if tc.models == 1 {
				assert.Contains(t, public, "native inference refused")
				assert.NotContains(t, public, "upstream token exchange failed")
			}
			if tc.echoKeyFields {
				const expected = "native inference refused: account [REDACTED]; key [REDACTED]; retain other details"
				assert.True(t, strings.Contains(public, expected), "public failure summary must redact parsed key fields only")
				views := responseOverviews(t, public)
				require.Len(t, views, 1)
				require.Len(t, views[0].Attempts, 1)
				require.NotNil(t, views[0].Attempts[0].Error)
				assert.True(t, views[0].Attempts[0].Error.Message == expected, "attempt summary must redact parsed key fields only")
				selected, err := SelectStackCatalog(ctx, stack, "default", nil, StackCatalogOptions{Client: client})
				require.NoError(t, err)
				_, err = selected.Model.DoGenerate(ctx, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}, MaxOutputTokens: new(16)})
				var native *provider.APICallError
				require.ErrorAs(t, err, &native)
				assert.Equal(t, http.StatusBadRequest, native.StatusCode)
				var raw struct {
					Error struct{ Message string }
				}
				require.NoError(t, json.Unmarshal([]byte(native.ResponseBody), &raw))
				assert.True(t, raw.Error.Message == "native inference refused: account "+credential["clientEmail"]+"; key "+credential["privateKey"]+"; retain other details", "summary redaction must not rewrite the native error body")
			}
			var generation []byte
			if exchanges.Load() > 0 {
				observed.agent.Close(context.Background())
				generation, err = json.Marshal(observed.env.SingleGenerationJSON(t))
				require.NoError(t, err)
			}
			capture := public + observed.logs.String() + testMetrics(t, observed.telemetry) + string(generation)
			for _, marker := range []string{oauthDetail, issuer, bearer, "malformed-vertex-credential-sentinel", "invalid-publisher-sentinel", "PRIVATE KEY"} {
				assert.False(t, strings.Contains(capture, marker), "credential material must not reach capture")
			}
		})
	}
}
