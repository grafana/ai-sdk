package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/discovery"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

func TestVertexCatalog_NativeIngress(t *testing.T) {
	const vertexModel = "claude-sonnet-4-6"
	const vertexPath = "/v1/projects/example-project/locations/us-east5/publishers/anthropic/models/claude-sonnet-4-6:"
	const wirePrompt = `"prompt":[{"role":"user","content":[{"type":"text","text":"hi"}]}]`
	var seen []string
	var vertexBodies []map[string]any
	var vertexHeaders []http.Header
	var breakStream bool
	var directHeaders http.Header
	client := &http.Client{Transport: selectionTransport(func(r *http.Request) (*http.Response, error) {
		defer func() { _ = r.Body.Close() }()
		var status int
		var reply string
		contentType := "application/json"
		switch r.URL.Host {
		case "oauth2.googleapis.com":
			assert.Equal(t, "/token", r.URL.Path)
			status, reply = http.StatusOK, `{"access_token":"dummy-vertex-token","token_type":"Bearer","expires_in":3600}`
		case translationAnthropicHost:
			seen = append(seen, "direct")
			directHeaders = r.Header.Clone()
			assert.Equal(t, "dummy-direct-key", r.Header.Get("X-Api-Key"))
			status, reply = http.StatusServiceUnavailable, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`
		case "us-east5-aiplatform.googleapis.com":
			seen = append(seen, "vertex")
			vertexHeaders = append(vertexHeaders, r.Header.Clone())
			assert.Empty(t, r.URL.RawQuery)
			assert.Equal(t, "Bearer dummy-vertex-token", r.Header.Get("Authorization"))
			assert.Empty(t, r.Header.Get("Anthropic-Version"))
			assert.Empty(t, r.Header.Get("X-Api-Key"))
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			assert.Equal(t, "vertex-2023-10-16", body["anthropic_version"])
			assert.NotContains(t, body, "model")
			vertexBodies = append(vertexBodies, body)
			status, reply = http.StatusOK, translationAnthropicBody
			if body["stream"] == true {
				assert.Equal(t, vertexPath+"streamRawPredict", r.URL.Path)
				contentType, reply = "text/event-stream", vertexFixtureStream(breakStream)
			} else {
				assert.Equal(t, vertexPath+"rawPredict", r.URL.Path)
			}
		default:
			return nil, fmt.Errorf("unexpected authority %q", r.URL.Host)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	})}
	file := config.File{Models: map[string]config.Model{
		"assistant-main": {Name: "Assistant", Aliases: []string{"assistant"}, Primary: config.Primary{Provider: "direct", Model: "claude-sonnet-4-6"}, Fallback: []config.Primary{{Provider: "gcp", Publisher: new(config.VertexPublisherAnthropic), Model: vertexModel}}},
		"vertex-first":   {Name: "Vertex first", Primary: config.Primary{Provider: "gcp", Publisher: new(config.VertexPublisherAnthropic), Model: vertexModel}, Fallback: []config.Primary{{Provider: "direct", Model: "claude-sonnet-4-6"}}},
		"vertex-main":    {Name: "Vertex", Aliases: []string{"vertex-alias"}, Primary: config.Primary{Provider: "gcp", Publisher: new(config.VertexPublisherAnthropic), Model: vertexModel}},
	}}
	account := config.ResolvedVertex{Project: "example-project", Location: "us-east5", Auth: config.VertexServiceAccount, ServiceAccountKey: vertexFixtureKey(t, "fixture@example.test")}
	resolved := map[string]config.ResolvedProvider{
		"direct": {Type: "anthropic", APIKey: "dummy-direct-key", BaseURL: "https://" + translationAnthropicHost},
		"gcp":    {Type: "vertex", Vertex: &account},
	}
	models, err := buildOperatorCatalog(file, resolved, client, nativemodel.NewAnthropic, func(instance string, account config.ResolvedVertex, publisher catalog.VertexPublisher, id string) (provider.LanguageModel, error) {
		assert.Equal(t, "gcp", instance)
		return anthropic.NewVertexWithCredentials(t.Context(), account.Location, account.Project, id, []byte(account.ServiceAccountKey), anthropic.WithHTTPClient(client), anthropic.WithRequestOptions(option.WithMaxRetries(0)))
	}, ConfiguredIdentity)
	require.NoError(t, err)
	listed, err := models.ListModels(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 3)
	assert.Equal(t, []string{"assistant"}, listed[0].Aliases)
	assert.Equal(t, catalog.ConfiguredCandidate{ProviderInstance: "gcp", Provider: "vertex", Publisher: catalog.VertexPublisherAnthropic, ModelID: vertexModel}, listed[0].Candidates[1])
	assert.Empty(t, seen)

	runtime, err := execution.New(execution.Config{Selector: NewSelector(models, &BYOKOptions{Client: client, Factory: BYOKIdentity}, nil), Limits: execution.DefaultLimits})
	require.NoError(t, err)
	chat, err := chatcompletions.New(runtime)
	require.NoError(t, err)
	msg, err := messages.New(runtime)
	require.NoError(t, err)
	wire, err := providerv4.New(runtime)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(callerContext(t, gatewayauth.ConfiguredAccounts), 5*time.Second)
	defer cancel()
	t.Run("authenticated discovery projection", func(t *testing.T) {
		get := discovery.New(models, nil, providerv4.DiscoveryProjection{}, providerv4.NewHostErrorWriter())
		resp := httptest.NewRecorder()
		get.ServeHTTP(resp, httptest.NewRequestWithContext(ctx, http.MethodGet, "/config", nil))
		require.Equal(t, http.StatusOK, resp.Code)
		assert.Contains(t, resp.Body.String(), `"aliases":["assistant"]`)
		assert.Contains(t, resp.Body.String(), `"provider":"vertex","providerModelId":"claude-sonnet-4-6","publisher":"anthropic"`)
		assert.Contains(t, resp.Body.String(), `"provider":"anthropic","providerModelId":"claude-sonnet-4-6"}`)
		assert.NotContains(t, resp.Body.String(), "example-project")
		assert.NotContains(t, resp.Body.String(), "us-east5")
		assert.NotContains(t, resp.Body.String(), "service-account")
		assert.Empty(t, seen)
	})
	for _, tc := range []struct {
		name, path, body string
		handler          http.Handler
		fallback         bool
	}{
		{"Messages", messages.Path, `{"model":"assistant","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}],"output_config":{"effort":"high"},"tool_choice":{"type":"auto","disable_parallel_tool_use":true}}`, msg, true},
		{"Chat", chatcompletions.Path, `{"model":"assistant","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}],"parallel_tool_calls":false}`, chat, true},
		{"ProviderWire", "/language-model", `{` + wirePrompt + `,"headers":{"X-Client-Probe":"preserved"},"providerOptions":{"anthropic":{"effort":"high","fallbacks":"default"},"vertex":{"effort":"low","labels":{"example":"not-consumed"}}}}`, wire, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen, vertexBodies, vertexHeaders = nil, nil, nil
			resp := serveVertexAdapter(ctx, tc.handler, tc.path, tc.body, "vertex-alias", false)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			if tc.fallback {
				assert.Equal(t, []string{"direct", "vertex"}, seen)
			} else {
				assert.Equal(t, []string{"vertex"}, seen)
				assert.Contains(t, resp.Body.String(), "fallbacks")
				require.Len(t, vertexHeaders, 1)
				assert.Equal(t, "preserved", vertexHeaders[0].Get("X-Client-Probe"))
				assert.Empty(t, vertexHeaders[0].Get("X-Vertex-AI-Labels"))
			}
			assert.Contains(t, resp.Body.String(), "answer")
			if tc.name == "ProviderWire" {
				assert.Contains(t, resp.Body.String(), `"providerInstance":"gcp","publisher":"anthropic","outcome":"selected"`)
			}
			require.Len(t, vertexBodies, 1)
			body := vertexBodies[0]
			assert.NotContains(t, body, "fallbacks")
			if tc.name != "Chat" {
				require.IsType(t, map[string]any{}, body["output_config"])
				assert.Equal(t, "high", body["output_config"].(map[string]any)["effort"])
			}
			if tc.fallback {
				require.IsType(t, map[string]any{}, body["tool_choice"])
				assert.Equal(t, true, body["tool_choice"].(map[string]any)["disable_parallel_tool_use"])
				assert.Contains(t, fmt.Sprint(body["tools"]), "lookup")
			}
		})
	}

	t.Run("ProviderWire streaming at native boundary", func(t *testing.T) {
		seen = nil
		resp := serveVertexAdapter(ctx, wire, "/language-model", "{"+wirePrompt+"}", "assistant", true)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Equal(t, []string{"direct", "vertex"}, seen)
		assert.Contains(t, resp.Body.String(), `"type":"text-delta"`)
		assert.Contains(t, resp.Body.String(), `"type":"finish"`)
		assert.Contains(t, resp.Body.String(), "native-vertex-model")
	})

	t.Run("stream output prevents another attempt", func(t *testing.T) {
		seen, breakStream = nil, true
		defer func() { breakStream = false }()
		resp := serveVertexAdapter(ctx, wire, "/language-model", "{"+wirePrompt+"}", "vertex-first", true)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Contains(t, resp.Body.String(), `"type":"text-delta"`)
		assert.Contains(t, resp.Body.String(), "interrupted")
		assert.Equal(t, []string{"vertex"}, seen)
	})

	seen = nil
	for _, control := range []string{
		`"headers":{"x-gOoG-User-Project":"other-project"}`,
		`"headers":{"X-Goog-Api-Key":"other-key"}`,
		`"providerOptions":{"anthropic":{"container":{"id":"other-container"}}}`,
		`"providerOptions":{"gateway":{"byok":{"vertex":[{"project":"other-project"}]}}}`,
	} {
		resp := serveVertexAdapter(ctx, wire, "/language-model", `{`+wirePrompt+`,`+control+`}`, "vertex-alias", false)
		assert.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
	}
	assert.Empty(t, seen)
	byok := serveVertexAdapter(callerContext(t, gatewayauth.RequestBYOK), wire, "/language-model", "{"+wirePrompt+"}", "vertex/gcp", false)
	assert.GreaterOrEqual(t, byok.Code, 400)
	assert.Empty(t, seen)

	serveVertexAdapter(ctx, wire, "/language-model", `{`+wirePrompt+`,"headers":{"X-Goog-User-Project":"harmless-for-direct"}}`, "assistant", false)
	assert.Equal(t, []string{"direct"}, seen)
	assert.Equal(t, "harmless-for-direct", directHeaders.Get("X-Goog-User-Project"))
}

func TestVertexCatalog_AccountIsolationAndModelConstruction(t *testing.T) {
	const primaryIssuer, otherIssuer = "primary@example.test", "other@example.test"
	const sharedModel, secondModel = "claude-sonnet-4-6", "claude-haiku-4-5@20251001"
	exchanges := map[string]int{}
	modelCalls := []string{}
	client := &http.Client{Transport: selectionTransport(func(r *http.Request) (*http.Response, error) {
		defer func() { _ = r.Body.Close() }()
		var body string
		switch r.URL.Host {
		case "oauth2.googleapis.com":
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			jwt := strings.Split(r.PostForm.Get("assertion"), ".")
			if len(jwt) != 3 {
				return nil, fmt.Errorf("missing fixture assertion")
			}
			claimBytes, err := base64.RawURLEncoding.DecodeString(jwt[1])
			if err != nil {
				return nil, err
			}
			var claims struct {
				Issuer string `json:"iss"`
			}
			if err := json.Unmarshal(claimBytes, &claims); err != nil {
				return nil, err
			}
			if claims.Issuer != primaryIssuer && claims.Issuer != otherIssuer {
				return nil, fmt.Errorf("unexpected fixture issuer")
			}
			exchanges[claims.Issuer]++
			body = fmt.Sprintf(`{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, claims.Issuer)
		case "us-east5-aiplatform.googleapis.com":
			_, path, _ := strings.Cut(r.URL.Path, "/models/")
			modelCalls = append(modelCalls, path+":"+r.Header.Get("Authorization"))
			body = translationAnthropicBody
		default:
			return nil, fmt.Errorf("unexpected authority %q", r.URL.Host)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	account := func(email string) config.ResolvedProvider {
		return config.ResolvedProvider{Type: "vertex", Vertex: &config.ResolvedVertex{
			Auth: config.VertexServiceAccount, Project: "same-project", Location: "us-east5", ServiceAccountKey: vertexFixtureKey(t, email),
		}}
	}
	file := config.File{Models: map[string]config.Model{
		"primary-model": {Name: "Primary", Aliases: []string{"primary-alias"}, Primary: config.Primary{Provider: "primary", Publisher: new(config.VertexPublisherAnthropic), Model: sharedModel}},
		"second-model":  {Name: "Second", Primary: config.Primary{Provider: "primary", Publisher: new(config.VertexPublisherAnthropic), Model: secondModel}},
		"other-model":   {Name: "Other", Primary: config.Primary{Provider: "other", Publisher: new(config.VertexPublisherAnthropic), Model: sharedModel}},
	}}
	constructed := map[string][]string{}
	models, err := buildOperatorCatalog(file, map[string]config.ResolvedProvider{"primary": account(primaryIssuer), "other": account(otherIssuer)}, client, nativemodel.NewAnthropic,
		func(instance string, account config.ResolvedVertex, publisher catalog.VertexPublisher, id string) (provider.LanguageModel, error) {
			constructed[instance] = append(constructed[instance], id)
			return anthropic.NewVertexWithCredentials(t.Context(), account.Location, account.Project, id, []byte(account.ServiceAccountKey), anthropic.WithHTTPClient(client), anthropic.WithRequestOptions(option.WithMaxRetries(0)))
		}, ConfiguredIdentity)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"primary": {sharedModel, secondModel}, "other": {sharedModel}}, constructed)
	assert.Empty(t, exchanges)
	assert.Empty(t, modelCalls)

	runtime, err := execution.New(execution.Config{Selector: NewSelector(models, nil, nil), Limits: execution.DefaultLimits})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(callerContext(t, gatewayauth.ConfiguredAccounts), 5*time.Second)
	defer cancel()
	for _, id := range []string{"primary-alias", "other-model", "second-model", "primary-model", "second-model"} {
		call, err := runtime.Call(ctx, id, provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, MaxOutputTokens: new(16)})
		require.NoError(t, err)
		_, err = call.Generate()
		call.Close()
		require.NoError(t, err)
	}
	assert.Equal(t, map[string]int{primaryIssuer: 2, otherIssuer: 1}, exchanges)
	assert.Equal(t, []string{
		sharedModel + ":rawPredict:Bearer " + primaryIssuer,
		sharedModel + ":rawPredict:Bearer " + otherIssuer,
		secondModel + ":rawPredict:Bearer " + primaryIssuer,
		sharedModel + ":rawPredict:Bearer " + primaryIssuer,
		secondModel + ":rawPredict:Bearer " + primaryIssuer,
	}, modelCalls)
}

func TestVertexCandidate_FailsClosed(t *testing.T) {
	descriptor := config.Primary{Provider: "gcp", Publisher: new(config.VertexPublisherAnthropic), Model: "claude-sonnet-4-6"}
	for _, tc := range []struct {
		name    string
		account *config.ResolvedVertex
	}{
		{"unresolved", nil},
		{"unknown auth", &config.ResolvedVertex{Auth: "unknown"}},
		{"missing explicit key", &config.ResolvedVertex{Auth: config.VertexServiceAccount}},
		{"ADC with explicit key", &config.ResolvedVertex{Auth: config.VertexDeploymentIdentity, ServiceAccountKey: "must-not-be-used"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, _, err := newVertexCandidate(tc.account, descriptor, func(string, config.ResolvedVertex, catalog.VertexPublisher, string) (provider.LanguageModel, error) {
				called = true
				return nil, nil
			})
			require.ErrorContains(t, err, `Vertex provider "gcp" is invalid`)
			assert.False(t, called)
		})
	}

	_, _, err := newVertexCandidate(&config.ResolvedVertex{Auth: config.VertexDeploymentIdentity}, descriptor, func(string, config.ResolvedVertex, catalog.VertexPublisher, string) (provider.LanguageModel, error) {
		return nil, fmt.Errorf("constructor included secret-marker")
	})
	require.ErrorContains(t, err, `constructing Vertex provider "gcp" failed`)
	assert.NotContains(t, err.Error(), "secret-marker")
}

func serveVertexAdapter(ctx context.Context, handler http.Handler, path, body, id string, streaming bool) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(providerv4.HeaderModelID, id)
	req.Header.Set(providerv4.HeaderStreaming, strconv.FormatBool(streaming))
	req.Header.Set(providerv4.HeaderSpecificationVersion, "4")
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	return resp
}

func vertexFixtureStream(interrupted bool) string {
	start := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"native-vertex-model\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"answer\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	if interrupted {
		return start + "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"interrupted\"}}\n\n"
	}
	return start + "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
}

func vertexFixtureKey(t *testing.T, email string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	doc, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": email, "token_uri": "https://oauth2.googleapis.com/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	})
	require.NoError(t, err)
	return string(doc)
}
