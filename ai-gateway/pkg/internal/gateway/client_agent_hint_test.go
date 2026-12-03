package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/extension"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/grafana/ai-sdk/provider"
)

const sessionHintSentinel = "private-session_ABC-01"

func TestClaudeCodeHint(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers http.Header
		want    string
	}{
		{name: "missing"},
		{name: "not user agent", headers: http.Header{"User-Agent": {"claude-code"}}},
		{name: "canonical", headers: http.Header{claudeSessionHeader: {sessionHintSentinel}}, want: sessionHintSentinel},
		{name: "mixed case name; same value", headers: http.Header{"x-CLAUDE-Code-session-ID": {sessionHintSentinel}}, want: sessionHintSentinel},
		{name: "minimum", headers: http.Header{claudeSessionHeader: {"Z"}}, want: "Z"},
		{name: "maximum", headers: http.Header{claudeSessionHeader: {strings.Repeat("z", 128)}}, want: strings.Repeat("z", 128)},
		{name: "oversize", headers: http.Header{claudeSessionHeader: {strings.Repeat("z", 129)}}},
		{name: "empty", headers: http.Header{claudeSessionHeader: {""}}},
		{name: "no values", headers: http.Header{claudeSessionHeader: nil}},
		{name: "space", headers: http.Header{claudeSessionHeader: {" a "}}},
		{name: "control", headers: http.Header{claudeSessionHeader: {"a\tb"}}},
		{name: "unicode", headers: http.Header{claudeSessionHeader: {"café"}}},
		{name: "punctuation", headers: http.Header{claudeSessionHeader: {"a.b"}}},
		{name: "coalesced", headers: http.Header{claudeSessionHeader: {"a,b"}}},
		{name: "identical duplicate", headers: http.Header{claudeSessionHeader: {"a", "a"}}},
		{name: "case conflict", headers: http.Header{claudeSessionHeader: {"a"}, "x-claude-code-session-id": {"b"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := claudeCodeHint(tc.headers)
			if tc.want == "" {
				assert.False(t, ok)
				assert.Empty(t, got)
				return
			}
			require.True(t, ok)
			assert.Equal(t, clientAgentHint{agent: clientAgentClaudeCode, sessionID: tc.want}, got)
		})
	}
}

func TestClaudeCodeHint_MountedBoundary(t *testing.T) {
	type observation struct {
		hint    clientAgentHint
		present bool
		caller  gatewayauth.Caller
	}
	seen := make(chan observation, 16)
	probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hint, present := r.Context().Value(clientAgentHintKey{}).(clientAgentHint)
		caller, _ := gatewayauth.CallerFromContext(r.Context())
		seen <- observation{hint: hint, present: present, caller: caller}
		w.WriteHeader(http.StatusNoContent)
	})
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{configureRoutes: func(gw *Gateway) {
		routes := productionRoutes(probe, probe, probe, probe, probe, probe)
		var err error
		gw.handler, err = newHandler(gatewayauth.AccessPolicy{Mode: gatewayauth.AccessModeCloud}, gw.sinks.telemetry, routes)
		require.NoError(t, err)
	}})
	h.createTeamCatalog(t)
	user := session(h.host.AddSession(types.TypeUser, "hint-user", testNamespace))
	anonymous := session(h.host.AddSession(types.TypeAnonymous, "hint-anon", testNamespace))
	wantedHint := clientAgentHint{agent: clientAgentClaudeCode, sessionID: sessionHintSentinel}
	for _, tc := range []struct {
		name, route string
		method      string
		values      []string
		auth        credential
		status      int
		access      gatewayauth.AccountAccess
		hint        clientAgentHint
	}{
		{name: "authorized", route: "modelcatalogs/team/v1/messages", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.CatalogAccounts, hint: wantedHint},
		{name: "duplicate", route: "modelcatalogs/team/v1/messages", method: http.MethodPost, values: []string{sessionHintSentinel, sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.CatalogAccounts},
		{name: "ordinary", route: "modelcatalogs/team/v1/messages", method: http.MethodPost, auth: user, status: 204, access: gatewayauth.CatalogAccounts},
		{name: "namespace Messages", route: "v1/messages", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.RequestBYOK},
		{name: "catalog Chat", route: "modelcatalogs/team/v1/chat/completions", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.CatalogAccounts},
		{name: "catalog ProviderWire", route: "modelcatalogs/team/language-model", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.CatalogAccounts},
		{name: "catalog discovery", route: "modelcatalogs/team/config", method: http.MethodGet, values: []string{sessionHintSentinel}, auth: user, status: 204, access: gatewayauth.CatalogAccounts},
		{name: "denied", route: "modelcatalogs/team/v1/messages", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: anonymous, status: 403},
		{name: "missing parent", route: "modelcatalogs/missing/v1/messages", method: http.MethodPost, values: []string{sessionHintSentinel}, auth: user, status: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequestWithContext(t.Context(), tc.method, h.url(tc.route), nil)
			require.NoError(t, err)
			tc.auth(request)
			for _, value := range tc.values {
				request.Header.Add("x-CLAUDE-Code-session-ID", value)
			}
			status, body := do(t, request)
			require.Equal(t, tc.status, status, body)
			if tc.access == "" {
				assert.Empty(t, seen, "adapter must not run")
				return
			}
			require.Len(t, seen, 1)
			got := <-seen
			assert.Equal(t, tc.hint, got.hint)
			assert.Equal(t, tc.hint != (clientAgentHint{}), got.present)
			assert.Equal(t, tc.access, got.caller.AccountAccess())
			assert.Equal(t, "user:hint-user", got.caller.Identity)
		})
	}
	callRPC := func(t *testing.T, name string, headers map[string]*pluginv3.StringList) *pluginv3.CallRouteResponse {
		t.Helper()
		token, err := h.host.Exchange(t.Context(), platformhost.RouterService, delegation(h.serviceToken(t, testInternalService)))
		require.NoError(t, err)
		request := &pluginv3.CallRouteRequest{}
		request.SetMethod(http.MethodPost)
		request.SetGroup(h.host.Config().Group)
		request.SetVersion(h.host.Config().Version)
		request.SetNamespace(testNamespace)
		request.SetPath("/v1/messages")
		request.SetUrl(strings.Replace(RoutePrefix(), "{namespace}", testNamespace, 1) + "/modelcatalogs/" + name + "/v1/messages")
		parent := &pluginv3.RouteResource{}
		parent.SetResource(catalogPlural)
		parent.SetName(testCatalogName)
		parent.SetRaw(testCatalogParent(t, nil))
		request.SetParent(parent)
		request.SetHeaders(headers)
		stream, err := h.served.BareRouteClient().CallRoute(metadata.AppendToOutgoingContext(t.Context(), "x-access-token", token), request)
		require.NoError(t, err)
		response, err := stream.Recv()
		require.NoError(t, err)
		_, err = stream.Recv()
		require.ErrorIs(t, err, io.EOF)
		return response
	}
	single := pluginv3.StringList_builder{Values: []string{sessionHintSentinel}}.Build()
	t.Run("mismatched RPC parent", func(t *testing.T) {
		response := callRPC(t, "other", map[string]*pluginv3.StringList{claudeSessionHeader: single})
		assert.EqualValues(t, http.StatusInternalServerError, response.GetCode())
		assert.JSONEq(t, `{"type":"error","error":{"type":"api_error","message":"internal error"}}`, string(response.GetBody()))
		assert.Empty(t, seen, "adapter must not run")
	})
	t.Run("case-variant RPC headers for matching parent", func(t *testing.T) {
		headers := map[string]*pluginv3.StringList{"x-claude-code-session-id": single}
		response := callRPC(t, testCatalogName, headers)
		require.EqualValues(t, http.StatusNoContent, response.GetCode())
		require.Len(t, seen, 1)
		assert.Equal(t, wantedHint, (<-seen).hint)

		headers[claudeSessionHeader] = single
		response = callRPC(t, testCatalogName, headers)
		require.EqualValues(t, http.StatusNoContent, response.GetCode())
		require.Len(t, seen, 1)
		assert.False(t, (<-seen).present, "folded RPC duplicates must not produce a hint")
	})
}

type hintInspection struct {
	hint    clientAgentHint
	present bool
	call    extension.Call
	options provider.CallOptions
}

type hintInspector chan hintInspection

var _ extension.RequestInspector = hintInspector(nil)

func (probe hintInspector) InspectRequest(ctx context.Context, call *extension.Call, options provider.CallOptions) error {
	hint, present := ctx.Value(clientAgentHintKey{}).(clientAgentHint)
	select {
	case probe <- hintInspection{hint: hint, present: present, call: *call, options: options}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestClaudeCodeHint_MountedMessagesKeepInferenceUnchanged(t *testing.T) {
	probe := make(hintInspector, 16)
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{
		routeDeadline: 5 * time.Second,
		extensions:    []extension.Definition{gatewayDefinition("hint-test-inspector", probe)},
	})
	native := newFakeAnthropic(t)
	type nativeTarget struct{ method, host, path, requestURI string }
	targets := make(chan nativeTarget, 16)
	useNativeAnthropicHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case targets <- nativeTarget{r.Method, r.Host, r.URL.Path, r.RequestURI}:
		case <-r.Context().Done():
			return
		}
		native.server.Config.Handler.ServeHTTP(w, r)
	}))
	h.createTeamCatalog(t)
	user := session(h.host.AddSession(types.TypeUser, "messages-hint-user", testNamespace))
	type inference struct {
		extension extension.Call
		options   provider.CallOptions
		body      string
		headers   http.Header
		target    nativeTarget
	}
	controls := map[bool]inference{}
	var inspectedIDs, completedIDs []string
	for _, tc := range []struct {
		name   string
		values []string
		valid  bool
	}{
		{name: "untagged"},
		{name: "accepted", values: []string{sessionHintSentinel}, valid: true},
		{name: "oversized", values: []string{strings.Repeat("z", 129)}},
		{name: "malformed", values: []string{sessionHintSentinel + ".bad"}},
		{name: "coalesced", values: []string{sessionHintSentinel + ",other"}},
		{name: "conflicting", values: []string{sessionHintSentinel, "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, streaming := range []bool{false, true} {
				body := `{"model":"team","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`
				if streaming {
					body = strings.TrimSuffix(body, "}") + `,"stream":true}`
				}
				request := chatRequest(t, h.catalogURL("v1/messages"), body, user).WithContext(t.Context())
				for _, value := range tc.values {
					request.Header.Add(claudeSessionHeader, value)
				}
				response, err := http.DefaultClient.Do(request)
				require.NoError(t, err)
				payload, err := io.ReadAll(response.Body)
				_ = response.Body.Close()
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, response.StatusCode, string(payload))
				assert.Contains(t, string(payload), `"model":"team-model"`)
				if streaming {
					assert.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))
					assert.Contains(t, string(payload), `"text":"first"`)
					assert.Contains(t, string(payload), `"text":"second"`)
					assert.Contains(t, string(payload), "event: message_stop")
				} else {
					assert.Contains(t, string(payload), `"stop_reason":"end_turn"`)
				}
				require.Len(t, targets, 1)
				target := <-targets
				assert.Equal(t, http.MethodPost, target.method)
				assert.Equal(t, "api.anthropic.com", target.host)
				assert.Equal(t, "/v1/messages", target.path)
				require.Len(t, probe, 1)
				inspected := <-probe
				assert.Equal(t, tc.valid, inspected.present)
				if tc.valid {
					assert.Equal(t, clientAgentHint{agent: clientAgentClaudeCode, sessionID: sessionHintSentinel}, inspected.hint)
				}
				assert.Equal(t, "user:messages-hint-user", inspected.call.CallerIdentity)
				assert.NotEmpty(t, inspected.call.CorrelationID)
				assert.NotContains(t, inspectedIDs, inspected.call.CorrelationID)
				inspectedIDs = append(inspectedIDs, inspected.call.CorrelationID)
				inspected.call.CorrelationID = ""
				headers := response.Header.Clone()
				headers.Del("Date")
				got := inference{inspected.call, inspected.options, string(payload), headers, target}
				if control, exists := controls[streaming]; exists {
					assert.Equal(t, control, got)
				} else {
					controls[streaming] = got
				}
			}
		})
	}
	calls := int(native.requests.Load())
	require.Equal(t, 12, calls)
	native.mu.Lock()
	for i, body := range native.bodies {
		assert.Equal(t, native.bodies[i%2], body, "native body bytes for call %d", i)
		assert.Equal(t, native.headers[i%2], native.headers[i], "native headers for call %d", i)
		assert.Equal(t, routeCatalogKey, native.headers[i].Get("X-Api-Key"))
		assert.Contains(t, body, `"model":"claude-sonnet"`)
		assert.NotContains(t, native.headers[i], claudeSessionHeader)
	}
	native.mu.Unlock()
	assert.Zero(t, h.anthropic.requests.Load(), "not routed to the operator catalog")
	scanner := bufio.NewScanner(strings.NewReader(h.logs.String()))
	for scanner.Scan() {
		var entry struct {
			Message string `json:"msg"`
			Route   string `json:"route"`
			Actor   string `json:"caller_identity"`
			ID      string `json:"correlation_id"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &entry))
		if entry.Message == "http request completed" && entry.Route == routeCatalogAnthropicMessages {
			assert.Equal(t, "user:messages-hint-user", entry.Actor)
			assert.NotEmpty(t, entry.ID)
			completedIDs = append(completedIDs, entry.ID)
		}
	}
	require.NoError(t, scanner.Err())
	assert.Equal(t, inspectedIDs, completedIDs, "HTTP and extension correlation must match in request order")
	for _, surface := range []string{strings.Join(native.recorded(), "\n"), h.logs.String(), h.metrics(t)} {
		assert.NotContains(t, surface, sessionHintSentinel)
		assert.NotContains(t, strings.ToLower(surface), string(clientAgentClaudeCode))
	}
}
