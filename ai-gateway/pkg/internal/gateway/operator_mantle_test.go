package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

const (
	mantleAccess       = "dummy-workload-access"
	mantleSecret       = "dummy-workload-secret"
	mantleSession      = "dummy-workload-session"
	mantleBearer       = "dummy-ambient-bearer"
	mantleModel        = "openai.gpt-6-luna"
	mantleGenericModel = "openai.gpt-oss-20b"
	mantleCatalog      = `providers:
  east: {type: bedrock-mantle, region: us-east-1}
  backup: {type: bedrock-mantle, region: us-east-2}
models:
  public:
    name: Public
    aliases: [alias]
    primary: {provider: east, model: openai.gpt-6-luna}
  generic:
    name: Generic
    primary: {provider: backup, model: openai.gpt-oss-20b}
`
)

func mantleCredentialsServer(t *testing.T, available bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/credentials":
			calls.Add(1)
			if available {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"AccessKeyId":%q,"SecretAccessKey":%q,"Token":%q,"Expiration":"2099-01-01T00:00:00Z"}`, mantleAccess, mantleSecret, mantleSession)
				return
			}
		default:
			t.Error("ambient endpoint received an inference call")
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	isolateOperatorBedrockAWS(t, server.URL+"/credentials")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", mantleBearer)
	t.Setenv("AWS_BEDROCK_BASE_URL", server.URL+"/untrusted")
	t.Setenv("AWS_REGION", "us-west-2")
	t.Setenv("AWS_ENDPOINT_URL", server.URL+"/untrusted")
	t.Setenv("OPENAI_BASE_URL", server.URL+"/untrusted")
	t.Setenv("OPENAI_API_KEY", "dummy-ambient-openai-key")
	return server, calls
}

func TestOperatorMantle_StartupIsLocalAndStrict(t *testing.T) {
	credentials, calls := mantleCredentialsServer(t, false)
	for _, tc := range []struct{ name, fields, target, want string }{
		{name: "valid", fields: ", region: us-east-1", target: mantleModel},
		{name: "missing region", target: mantleModel, want: ".region"},
		{name: "invalid region", fields: ", region: private.invalid", target: mantleModel, want: ".region"},
		{name: "base URL", fields: ", region: us-east-1, baseURL: 'https://private.invalid'", target: mantleModel, want: "only accept type and region"},
		{name: "key env", fields: ", region: us-east-1, apiKeyEnv: PRIVATE_ENV", target: mantleModel, want: "only accept type and region"},
		{name: "unlisted false", fields: ", region: us-east-1, serveAllModels: false", target: mantleModel, want: "only accept type and region"},
		{name: "empty blocklist", fields: ", region: us-east-1, modelBlocklist: []", target: mantleModel, want: "only accept type and region"},
		{name: "unknown field", fields: ", region: us-east-1, credential: private.invalid", target: mantleModel, want: "only accept type and region"},
		{name: "invalid target", fields: ", region: us-east-1", target: "https://private.invalid", want: ".primary.model"},
		{name: "ARN target", fields: ", region: us-east-1", target: "arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-oss-20b", want: ".primary.model"},
		{name: "Converse profile target", fields: ", region: us-east-1", target: "us.anthropic.claude-sonnet-4-6", want: ".primary.model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newStartupEnvironment(t, "")
			env.values["GF_PLUGIN_MODEL_CATALOG"] = fmt.Sprintf(`providers:
  east: {type: bedrock-mantle%s}
models:
  public:
    name: Public
    primary: {provider: east, model: %q}
`, tc.fields, tc.target)
			gw, logs, err := env.start(t)
			if tc.want == "" {
				require.NoError(t, err)
				assert.False(t, gw.Idle())
			} else {
				require.ErrorContains(t, err, tc.want)
				logs += err.Error()
			}
			for _, private := range []string{credentials.URL, mantleBearer, "private.invalid", "PRIVATE_ENV"} {
				assert.NotContains(t, logs, private)
			}
			assert.Empty(t, env.secrets)
			assert.Zero(t, calls.Load())
		})
	}
}

func TestOperatorMantle_AccessBoundaries(t *testing.T) {
	credentials, calls := mantleCredentialsServer(t, false)
	var nativeCalls atomic.Int32
	useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nativeCalls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{"GF_PLUGIN_MODEL_CATALOG": mantleCatalog}})
	token := h.serviceToken(t, testInternalService)
	internal := accessToken(token)
	user := session(h.host.AddSession(types.TypeUser, "mantle-user", testNamespace))
	status, body := do(t, discoveryRequest(t, h.url("config"), internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"models":[{"id":"generic","name":"Generic","specification":{"specificationVersion":"v4","provider":"grafana","modelId":"generic"},"gateway":{"aliases":[],"primary":{"providerInstance":"backup","provider":"bedrock-mantle","providerModelId":"openai.gpt-oss-20b"},"fallbacks":[]}},{"id":"public","name":"Public","specification":{"specificationVersion":"v4","provider":"grafana","modelId":"public"},"gateway":{"aliases":["alias"],"primary":{"providerInstance":"east","provider":"bedrock-mantle","providerModelId":"openai.gpt-6-luna"},"fallbacks":[]}}]}`, body)
	const mantleBYOK = `{"prompt":[],"providerOptions":{"gateway":{"byok":{"bedrock-mantle":[{"apiKey":"dummy-request-key"}]}}}}`
	for _, tc := range []struct {
		name, id, body string
		auth           credential
		status         int
	}{
		{"unlisted instance", "east/" + mantleModel, unaryBody, internal, http.StatusNotFound},
		{"unlisted provider", "bedrock-mantle/" + mantleModel, unaryBody, internal, http.StatusNotFound},
		{"not a public route", mantleModel, unaryBody, internal, http.StatusNotFound},
		{"instance is not a slug", "alias", `{"prompt":[],"providerOptions":{"gateway":{"only":["east"]}}}`, internal, http.StatusBadRequest},
		{"configured request BYOK", "alias", mantleBYOK, internal, http.StatusBadRequest},
		{"request account", "bedrock-mantle/" + mantleModel, mantleBYOK, user, http.StatusBadRequest},
		{"unauthorized", "alias", unaryBody, accessToken(h.serviceToken(t, "denied-service")), http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), tc.id, tc.body, false, tc.auth))
			assert.Equal(t, tc.status, status, body)
			assert.NotContains(t, body, credentials.URL)
			assert.NotContains(t, body, "dummy-request-key")
		})
	}
	providers := map[string]any{"east": map[string]any{"type": "bedrock-mantle", "region": "us-east-1"}}
	status, body = sendObject(t, t.Context(), http.MethodPost, catalogURL(h.server.URL, ""), token, catalogDocument(t, providers, nil))
	assert.Equal(t, http.StatusBadRequest, status, body)
	assert.Contains(t, body, "providers.east.type")
	h.createTeamCatalog(t)
	status, body = do(t, catalogLanguageRequest(t, h.catalogURL("language-model"), "alias", unaryBody, false, user))
	assert.Equal(t, http.StatusNotFound, status, body)
	assert.Zero(t, calls.Load(), "rejected requests must not reach workload credentials")
	assert.Zero(t, nativeCalls.Load())
}

func TestOperatorMantle_InvokesThroughPluginHost(t *testing.T) {
	_, credentialCalls := mantleCredentialsServer(t, true)
	primary := newFakeAnthropic(t)
	primary.failModel.Store("unavailable-primary")
	catalog := fmt.Sprintf(`providers:
  east: {type: bedrock-mantle, region: us-east-1}
  backup: {type: bedrock-mantle, region: us-east-2}
  direct: {type: anthropic, apiKeyEnv: ANTHROPIC_SECRET, baseURL: %s}
models:
  public:
    name: Public
    aliases: [alias]
    primary: {provider: east, model: openai.gpt-6-luna}
  mixed:
    name: Mixed
    primary: {provider: direct, model: unavailable-primary}
    fallback: [{provider: backup, model: openai.gpt-oss-20b}]
`, primary.server.URL)
	type call struct {
		host, model, instructions string
		input                     json.RawMessage
		stream                    bool
		store                     *bool
	}
	calls := make(chan call, 16)
	useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		raw, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) {
			return
		}
		var body struct {
			Model        string
			Instructions string
			Input        json.RawMessage
			Stream       bool
			Store        *bool
		}
		if !assert.NoError(t, json.Unmarshal(raw, &body)) {
			return
		}
		calls <- call{r.Host, body.Model, body.Instructions, body.Input, body.Stream, body.Store}
		region, path := "us-east-1", "/openai/v1/responses"
		if r.Host == testMantleEast2 {
			region, path = "us-east-2", "/v1/responses"
		}
		assert.Equal(t, path, r.URL.Path)
		auth := r.Header.Get("Authorization")
		assert.True(t, strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+mantleAccess+"/"), "expected workload SigV4 authentication")
		assert.Contains(t, auth, "/"+region+"/bedrock-mantle/aws4_request")
		assert.Equal(t, mantleSession, r.Header.Get("X-Amz-Security-Token"))
		assert.Equal(t, fmt.Sprintf("%x", sha256.Sum256(raw)), r.Header.Get("X-Amz-Content-Sha256"))
		w.Header().Set("X-Amz-Security-Token", mantleSession)
		w.Header().Set("X-Echo", mantleAccess)
		writeMantleTestResponse(w, body.Model, "resp_mantle", body.Stream)
	}))
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{"GF_PLUGIN_MODEL_CATALOG": catalog}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	assert.Zero(t, credentialCalls.Load())
	for _, tc := range []struct {
		name, route, id, body, host, model, want    string
		stream, fallback, continuedHistory, refused bool
	}{
		{name: "wire unary alias", route: "language-model", id: "alias", body: strings.TrimSuffix(unaryBody, "}") + `,"providerOptions":{"openai":{"instructions":"be concise"}}}`, host: testMantleEast1, model: mantleModel, want: `"canonicalModelId":"public"`},
		{name: "wire explicit false", route: "language-model", id: "public", body: `{"prompt":[],"providerOptions":{"openai":{"store":false}}}`, host: testMantleEast1, model: mantleModel, want: `"canonicalModelId":"public"`},
		{name: "wire explicit true on fallback chain", route: "language-model", id: "mixed", body: `{"prompt":[],"providerOptions":{"openai":{"store":true}}}`, stream: true, refused: true},
		{name: "wire unary explicit true with malformed sibling", route: "language-model", id: "mixed", body: `{"prompt":[],"providerOptions":{"openai":{"store":true,"instructions":123}}}`, refused: true},
		{name: "wire streaming explicit true with malformed sibling", route: "language-model", id: "mixed", body: `{"prompt":[],"providerOptions":{"openai":{"store":true,"instructions":123}}}`, stream: true, refused: true},
		{name: "wire stream fallback", route: "language-model", id: "mixed", body: unaryBody, host: testMantleEast2, model: mantleGenericModel, want: `"provider":"anthropic","modelId":"unavailable-primary","providerInstance":"direct","outcome":"failed"`, stream: true, fallback: true},
		{name: "wire only", route: "language-model", id: "mixed", body: `{"prompt":[],"providerOptions":{"gateway":{"only":["bedrock-mantle"]}}}`, host: testMantleEast2, model: mantleGenericModel, want: `"totalProviderAttemptCount":1`},
		{name: "wire order", route: "language-model", id: "mixed", body: `{"prompt":[],"providerOptions":{"gateway":{"order":["bedrock-mantle"]}}}`, host: testMantleEast2, model: mantleGenericModel, want: `"totalProviderAttemptCount":1`},
		{name: "chat unary", route: "v1/chat/completions", body: `{"model":"alias","messages":[{"role":"user","content":"hi"}]}`, host: testMantleEast1, model: mantleModel, want: `"object":"chat.completion"`, continuedHistory: true},
		{name: "chat stream fallback", route: "v1/chat/completions", body: `{"model":"mixed","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true}}`, host: testMantleEast2, model: mantleGenericModel, want: `"completion_tokens":7`, stream: true, fallback: true, continuedHistory: true},
		{name: "messages unary", route: "v1/messages", body: `{"model":"public","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, host: testMantleEast1, model: mantleModel, want: `"type":"message"`, continuedHistory: true},
		{name: "responses unary", route: "v1/responses", body: `{"model":"public","input":"hi","store":false}`, host: testMantleEast1, model: mantleModel, want: `"object":"response"`, continuedHistory: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := primary.requests.Load()
			var req *http.Request
			if tc.route == "language-model" {
				req = catalogLanguageRequest(t, h.url(tc.route), tc.id, tc.body, tc.stream, internal)
			} else {
				req = chatRequest(t, h.url(tc.route), tc.body, internal)
			}
			status, body := do(t, req)
			if tc.refused {
				assert.Equal(t, http.StatusBadRequest, status, body)
				assert.Contains(t, body, `"param":"store"`)
				assert.Equal(t, before, primary.requests.Load())
				require.Empty(t, calls)
				return
			}
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, tc.want)
			assert.Contains(t, body, "Mantle answer")
			if tc.route == "language-model" {
				assert.Contains(t, body, `"provider":"bedrock-mantle.responses","modelId":"`+tc.model+`"`)
				assert.Contains(t, body, `"finalProvider":"bedrock-mantle"`)
				assert.Contains(t, body, `"outputTokens":{"total":7`)
				assert.Contains(t, body, `"openai":{"responseId":"resp_mantle"}`)
				if tc.stream {
					assert.Contains(t, body, `"type":"finish"`)
				}
			}
			if tc.route == "v1/chat/completions" && tc.stream {
				assert.Contains(t, body, "[DONE]")
			}
			for _, secret := range []string{mantleAccess, mantleSecret, mantleSession, mantleBearer} {
				assert.NotContains(t, body+h.logs.String(), secret)
			}
			if tc.fallback {
				assert.Equal(t, before+1, primary.requests.Load())
			} else {
				assert.Equal(t, before, primary.requests.Load())
			}
			select {
			case got := <-calls:
				assert.Equal(t, tc.host, got.host)
				assert.Equal(t, tc.model, got.model)
				assert.Equal(t, tc.stream, got.stream)
				if tc.id == "alias" {
					assert.Equal(t, "be concise", got.instructions)
				}
				if tc.continuedHistory {
					assert.JSONEq(t, `[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]`, string(got.input))
				}
				require.NotNil(t, got.store)
				assert.False(t, *got.store)
			default:
				t.Fatal("missing Mantle call")
			}
			assert.Empty(t, calls)
		})
	}
	assert.EqualValues(t, 2, credentialCalls.Load(), "instances share their workload chain across invocations")
}

func TestOperatorMantle_InferenceRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		status int
	}{
		{name: "unary body stalls", status: http.StatusGatewayTimeout},
		{name: "committed stream stalls", stream: true, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _ = mantleCredentialsServer(t, true)
			stopped, release := make(chan struct{}), make(chan struct{})
			defer close(release)
			var fallbackCalls atomic.Int32
			useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if r.Host == testMantleEast2 {
					fallbackCalls.Add(1)
					writeMantleTestResponse(w, mantleGenericModel, "resp_fallback", tc.stream)
					return
				}
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"type":"response.output_item.added","sequence_number":0,"output_index":0,"item":{"id":"msg_budget","type":"message","role":"assistant","status":"in_progress","content":[]}}`+"\n\n"+
						`data: {"type":"response.output_text.delta","sequence_number":1,"output_index":0,"content_index":0,"item_id":"msg_budget","delta":"partial output","logprobs":[]}`+"\n\n")
				} else {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
				}
				_ = http.NewResponseController(w).Flush()
				select {
				case <-r.Context().Done():
					close(stopped)
				case <-release:
				}
			}))
			catalog := strings.Replace(mantleCatalog, "  generic:", "    fallback: [{provider: backup, model: openai.gpt-oss-20b}]\n  generic:", 1)
			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{
				"GF_PLUGIN_MODEL_CATALOG": catalog, "GF_PLUGIN_INFERENCE_REQUEST_BUDGET": "1s",
			}})
			internal := accessToken(h.serviceToken(t, testInternalService))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "alias", unaryBody, tc.stream, internal).WithContext(ctx))
			require.Equal(t, tc.status, status, body)
			assert.Contains(t, body, `"code":"timeout"`)
			if tc.stream {
				assert.Contains(t, body, `"type":"text-delta","id":"msg_budget","delta":"partial output"`)
				assert.NotContains(t, body, `"type":"finish"`)
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("Mantle inference did not stop")
			}
			assert.Zero(t, fallbackCalls.Load())
			assert.Contains(t, h.metrics(t), `grafana_ai_gateway_inference_terminations_total{reason="budget_exhausted"} 1`)
		})
	}
}

func TestOperatorMantle_ProtectsFailureEvidence(t *testing.T) {
	_, _ = mantleCredentialsServer(t, true)
	useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Host == testMantleEast2 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"SignatureDoesNotMatch","message":"private signing diagnostic"}}`)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprintf(w, `{"error":{"type":"rate_limit_exceeded","message":%q}}`,
			"rate limited: "+mantleAccess+" "+r.Header.Get("X-Amz-Security-Token")+" "+r.Header.Get("Authorization"))
	}))
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{"GF_PLUGIN_MODEL_CATALOG": mantleCatalog}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	for _, stream := range []bool{false, true} {
		status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "alias", unaryBody, stream, internal))
		require.Equal(t, http.StatusTooManyRequests, status, body)
		assert.Contains(t, body, `"provider":"bedrock-mantle.responses"`)
		assert.Contains(t, body, `"message":"rate limited: [REDACTED] [REDACTED] [REDACTED]"`)
		for _, value := range []string{mantleAccess, mantleSession, "AWS4-HMAC-SHA256", "Signature="} {
			assert.NotContains(t, body+h.logs.String(), value)
		}
		status, body = do(t, catalogLanguageRequest(t, h.url("language-model"), "generic", unaryBody, stream, internal))
		require.Equal(t, http.StatusFailedDependency, status, body)
		assert.Contains(t, body, "AWS authentication failed")
		assert.Contains(t, body, `"statusCode":403`)
		assert.NotContains(t, body+h.logs.String(), "private signing diagnostic")
	}
}

func TestOperatorMantle_ProtectsResponseIDsAndCommittedDiagnostics(t *testing.T) {
	_, _ = mantleCredentialsServer(t, true)
	useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Stream bool }
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			return
		}
		id := r.Header.Get("X-Amz-Security-Token")
		if r.Host == testMantleEast1 {
			writeMantleTestResponse(w, mantleModel, id, request.Stream)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, `data: {"type":"response.created","sequence_number":0,"response":{"id":%q,"status":"in_progress","output":[]}}`+"\n\n", id)
		_, _ = fmt.Fprintf(w, `data: {"type":"response.in_progress","response":{"id":%q,"id":"resp_duplicate_probe","status":"in_progress","output":[]},"wireProbe":"duplicate frame"}`+"\n\n", id)
		_, _ = io.WriteString(w, `data: {"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_mantle","type":"message","role":"assistant","status":"in_progress","content":[]}}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","sequence_number":2,"output_index":0,"content_index":0,"item_id":"msg_mantle","delta":"partial output","logprobs":[]}`+"\n\n")
		_, _ = fmt.Fprintf(w, `data: {"type":"error","sequence_number":3,"code":"server_error","message":%q}`+"\n\n", "native diagnostic: "+id+" "+r.Header.Get("Authorization"))
	}))
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{"GF_PLUGIN_MODEL_CATALOG": mantleCatalog}})
	internal := accessToken(h.serviceToken(t, testInternalService))
	const raw = `{"prompt":[],"includeRawChunks":true}`
	for _, stream := range []bool{false, true} {
		status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "alias", raw, stream, internal))
		require.Equal(t, http.StatusOK, status, body)
		assert.Contains(t, body, "Mantle answer")
		assert.Contains(t, body, `"responseId":"[REDACTED]"`)
		assert.NotContains(t, body, mantleSession)
	}
	status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "generic", raw, true, internal))
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"delta":"partial output"`)
	assert.Contains(t, body, `"message":"native diagnostic: [REDACTED] [REDACTED]"`)
	assert.NotContains(t, body, "duplicate frame")
	for _, value := range []string{mantleAccess, mantleSession, "AWS4-HMAC-SHA256", "Signature="} {
		assert.NotContains(t, body+h.logs.String(), value)
	}
}

func TestOperatorMantle_ProtectsNestedAuthenticationDiagnostics(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed=%t", committed), func(t *testing.T) {
			_, _ = mantleCredentialsServer(t, true)
			useNativeMantleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if committed {
					_, _ = io.WriteString(w, `data: {"type":"response.output_item.added","sequence_number":0,"output_index":0,"item":{"id":"msg_mantle","type":"message","role":"assistant","status":"in_progress","content":[]}}`+"\n\n")
					_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","sequence_number":1,"output_index":0,"content_index":0,"item_id":"msg_mantle","delta":"partial output","logprobs":[]}`+"\n\n")
				}
				_, _ = io.WriteString(w, `data: {"type":"response.failed","sequence_number":2,"response":{"id":"resp_mantle","status":"failed","error":{"code":"SignatureDoesNotMatch","message":"private signing diagnostic"}}}`+"\n\n")
			}))
			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{env: map[string]string{"GF_PLUGIN_MODEL_CATALOG": mantleCatalog}})
			internal := accessToken(h.serviceToken(t, testInternalService))
			status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), "alias", `{"prompt":[],"includeRawChunks":true}`, true, internal))
			if committed {
				require.Equal(t, http.StatusOK, status, body)
				assert.Contains(t, body, `"type":"text-delta","id":"msg_mantle","delta":"partial output"`)
				assert.Contains(t, body, `"rawValue":{"message":"bedrock: AWS authentication failed"}`)
				assert.Contains(t, body, `"nativeError":{"message":"bedrock: AWS authentication failed"`)
			} else {
				require.Equal(t, http.StatusBadGateway, status, body)
				assert.Contains(t, body, `"outcome":"failed","error":{"message":"bedrock: AWS authentication failed"`)
			}
			assert.NotContains(t, body+h.logs.String(), "private signing diagnostic")
		})
	}
}

func writeMantleTestResponse(w http.ResponseWriter, model, id string, stream bool) {
	const item = `{"id":"msg_mantle","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Mantle answer","annotations":[]}]}`
	const usage = `{"input_tokens":13,"input_tokens_details":{"cached_tokens":0},"output_tokens":7,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":20}`
	base := fmt.Sprintf(`{"id":%q,"model":%q,"created_at":1700000000,"object":"response",`, id, model)
	completed := base + `"status":"completed","output":[` + item + `],"usage":` + usage + `}`
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, completed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []string{
		`{"type":"response.created","sequence_number":0,"response":` + base + `"status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_mantle","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":2,"output_index":0,"content_index":0,"item_id":"msg_mantle","delta":"Mantle answer","logprobs":[]}`,
		`{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":` + item + `}`,
		`{"type":"response.completed","sequence_number":4,"response":` + completed + `}`,
	} {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
	}
}
