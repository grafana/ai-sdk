package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const vertexBYOKModel = "vertex/anthropic/claude-sonnet-4-6"
const vertexBYOKNativeResponse = `{"id":"msg_vertex","type":"message","role":"assistant","model":"actual-vertex-model","content":[{"type":"text","text":"vertex answer"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`

func TestGateway_VertexBYOK(t *testing.T) {
	first := newGatewayVertexKey(t, "first@example.test")
	second := newGatewayVertexKey(t, "second@example.test")
	operator := newGatewayVertexKey(t, "operator@example.test")
	for _, tc := range []struct {
		name                   string
		tokenRejection         map[string]string
		inferenceStatus        int
		committedError         bool
		malformed, tooMany     bool
		status                 int
		wantTokens, wantModels []string
	}{
		{name: "malformed unused account", malformed: true, status: http.StatusBadRequest},
		{name: "selected account count exceeds attempt limit", tooMany: true, status: http.StatusBadRequest},
		{name: "token invalid grant", tokenRejection: map[string]string{first.email: "invalid_grant"}, status: http.StatusOK, wantTokens: []string{first.email, second.email}, wantModels: []string{second.email}},
		{name: "token exhaustion", tokenRejection: map[string]string{first.email: "invalid_grant", second.email: "invalid_grant"}, status: http.StatusBadGateway, wantTokens: []string{first.email, second.email}},
		{name: "unrelated token refusal", tokenRejection: map[string]string{first.email: "invalid_request"}, status: http.StatusBadGateway, wantTokens: []string{first.email}},
		{name: "inference unauthorized", inferenceStatus: http.StatusUnauthorized, status: http.StatusFailedDependency, wantTokens: []string{first.email}, wantModels: []string{first.email}},
		{name: "inference forbidden", inferenceStatus: http.StatusForbidden, status: http.StatusFailedDependency, wantTokens: []string{first.email}, wantModels: []string{first.email}},
		{name: "retryable inference setup", inferenceStatus: http.StatusServiceUnavailable, status: http.StatusOK, wantTokens: []string{first.email, second.email}, wantModels: []string{first.email, second.email}},
		{name: "committed stream error", committedError: true, status: http.StatusOK, wantTokens: []string{first.email}, wantModels: []string{first.email}},
	} {
		for _, stream := range []bool{false, true} {
			if tc.committedError && !stream {
				continue
			}
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				var mu sync.Mutex
				var tokens, models []string
				useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					switch r.Host {
					case "oauth2.googleapis.com":
						issuer := vertexBYOKIssuer(r)
						tokens = append(tokens, issuer)
						key := map[string]gatewayVertexKey{first.email: first, second.email: second}[issuer]
						if key.public == nil || !key.assertRequest(t, r) {
							t.Error("wrong signer at the fixed token endpoint")
							w.WriteHeader(http.StatusBadRequest)
							return
						}
						w.Header().Set("Content-Type", "application/json")
						if code := tc.tokenRejection[issuer]; code != "" {
							w.WriteHeader(http.StatusBadRequest)
							_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"oauth-private-marker"}`, code)
							return
						}
						_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, issuer)
					case "us-east5-aiplatform.googleapis.com", "aiplatform.googleapis.com":
						issuer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
						models = append(models, issuer)
						project, location, host := "request-project-one", "us-east5", "us-east5-aiplatform.googleapis.com"
						if issuer == second.email {
							project, location, host = "request-project-two", "global", "aiplatform.googleapis.com"
						}
						method := "rawPredict"
						if stream {
							method = "streamRawPredict"
						}
						assert.Equal(t, host, r.Host)
						assert.Equal(t, "/v1/projects/"+project+"/locations/"+location+"/publishers/anthropic/models/claude-sonnet-4-6:"+method, r.URL.EscapedPath())
						assert.Empty(t, r.URL.RawQuery)
						assert.Empty(t, r.Header.Get("X-Api-Key"))
						var body map[string]any
						assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
						assert.Equal(t, "vertex-2023-10-16", body["anthropic_version"])
						assert.NotContains(t, body, "model")
						assert.NotContains(t, body, "gateway")
						if tc.inferenceStatus != 0 && issuer == first.email {
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(tc.inferenceStatus)
							_, _ = fmt.Fprint(w, `{"type":"error","error":{"type":"authentication_error","message":"inference refusal invalid_grant"}}`)
						} else if stream {
							w.Header().Set("Content-Type", "text/event-stream")
							if tc.committedError {
								before, _, _ := strings.Cut(gatewayVertexStream, "event: content_block_stop")
								_, _ = fmt.Fprint(w, before+"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"after commit\"}}\n\n")
							} else {
								_, _ = fmt.Fprint(w, gatewayVertexStream)
							}
						} else {
							w.Header().Set("Content-Type", "application/json")
							_, _ = fmt.Fprint(w, vertexBYOKNativeResponse)
						}
					default:
						t.Errorf("unexpected fixture host %q", r.Host)
						w.WriteHeader(http.StatusBadRequest)
					}
				}))
				h := newVertexBYOKHarness(t, operator)
				accounts := []map[string]any{vertexBYOKAccount(t, first, "request-project-one", "us-east5"), vertexBYOKAccount(t, second, "request-project-two", "global")}
				byok := map[string]any{"vertex": accounts}
				head := vertexBYOKModel
				if tc.tooMany {
					for len(accounts) <= config.MaxProviderAttempts {
						accounts = append(accounts, accounts[0])
					}
					byok["vertex"] = accounts
				}
				if tc.malformed {
					head = "anthropic/request-model"
					byok["anthropic"] = []map[string]string{{"apiKey": "dummy-direct"}}
					accounts[1]["googleCredentials"] = map[string]string{"clientEmail": second.email, "privateKey": "bad-private-key"}
				}
				req := vertexBYOKRequest(t, t.Context(), h, stream, byok)
				req.Header.Set(providerv4.HeaderModelID, head)
				status, body := do(t, req)
				assert.Equal(t, tc.status, status, body)
				mu.Lock()
				assert.Equal(t, tc.wantTokens, tokens)
				assert.Equal(t, tc.wantModels, models)
				mu.Unlock()
				if tc.malformed || tc.tooMany {
					assert.Zero(t, h.anthropic.requests.Load())
					assert.Contains(t, body, "requires supported provider arrays with valid accounts")
					assert.NotContains(t, body, `"execution"`)
				} else {
					assert.Contains(t, body, `"provider":"vertex"`)
					assert.Contains(t, body, `"publisher":"anthropic"`)
					assert.Contains(t, body, `"modelId":"claude-sonnet-4-6"`)
					assert.Contains(t, body, `"requestedModelId":"`+vertexBYOKModel+`"`)
					assert.NotContains(t, body, `"providerInstance"`)
					assert.NotContains(t, body, `"canonicalModelId"`)
				}
				if tc.inferenceStatus != 0 {
					assert.Contains(t, body, "inference refusal invalid_grant")
					assert.Contains(t, body, fmt.Sprintf(`"statusCode":%d`, tc.inferenceStatus))
				} else if len(tc.tokenRejection) != 0 {
					assert.Contains(t, body, "upstream token exchange failed")
					if tc.status == http.StatusOK {
						assert.Regexp(t, `\"outcome\":\"failed\".*\"outcome\":\"selected\"`, body)
					}
				}
				if tc.status == http.StatusOK {
					metrics := h.metrics(t)
					assert.Contains(t, metrics, `model="byok"`)
					assert.NotContains(t, metrics, vertexBYOKModel)
					assert.Contains(t, body, "vertex answer")
					assert.Contains(t, body, "actual-vertex-model")
				}
				if tc.committedError {
					assert.Contains(t, body, "after commit")
					assert.Contains(t, body, `"outcome":"selected"`)
				}
				for _, secret := range []string{"PRIVATE KEY", "oauth-private-marker", first.email, second.email, operator.email, "bad-private-key"} {
					assert.NotContains(t, body, secret)
					assert.NotContains(t, h.logs.String(), secret)
				}
			})
		}
	}
}

func TestGateway_VertexBYOKConcurrentLifetime(t *testing.T) {
	blocked := newGatewayVertexKey(t, "blocked@example.test")
	survivor := newGatewayVertexKey(t, "survivor@example.test")
	operator := newGatewayVertexKey(t, "operator@example.test")
	tokenStarted, tokenCanceled, streamStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	allowStreamFinish := make(chan struct{})
	finish := sync.OnceFunc(func() { close(allowStreamFinish) })
	defer finish()
	markBlocked := sync.OnceFunc(func() { close(tokenStarted) })
	markCanceled := sync.OnceFunc(func() { close(tokenCanceled) })
	markStream := sync.OnceFunc(func() { close(streamStarted) })
	var mu sync.Mutex
	var tokens, inference []string
	useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "oauth2.googleapis.com" {
			issuer := vertexBYOKIssuer(r)
			mu.Lock()
			tokens = append(tokens, issuer)
			mu.Unlock()
			key := map[string]gatewayVertexKey{blocked.email: blocked, survivor.email: survivor}[issuer]
			if key.public == nil || !key.assertRequest(t, r) {
				t.Error("wrong signer at the fixed token endpoint")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if issuer == blocked.email {
				_, _ = fmt.Fprint(w, `{"access_token":`)
				assert.NoError(t, http.NewResponseController(w).Flush())
				markBlocked()
				select {
				case <-r.Context().Done():
					_, _ = fmt.Fprintf(w, `%q,"token_type":"Bearer","expires_in":3600}`, issuer)
					markCanceled()
				case <-time.After(6 * time.Second):
					t.Error("credential exchange outlived the canceled request")
				}
				return
			}
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, issuer)
			return
		}
		bearer := r.Header.Get("Authorization")
		mu.Lock()
		inference = append(inference, bearer)
		mu.Unlock()
		assert.Equal(t, "Bearer "+survivor.email, bearer)
		assert.Contains(t, r.URL.Path, "/projects/survivor-project/")
		if strings.HasSuffix(r.URL.Path, ":streamRawPredict") {
			w.Header().Set("Content-Type", "text/event-stream")
			first, tail, _ := strings.Cut(gatewayVertexStream, "\n\n")
			_, _ = fmt.Fprint(w, first+"\n\n")
			assert.NoError(t, http.NewResponseController(w).Flush())
			markStream()
			select {
			case <-allowStreamFinish:
				_, _ = fmt.Fprint(w, tail)
			case <-r.Context().Done():
				t.Error("unrelated cancellation ended the survivor's stream")
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, vertexBYOKNativeResponse)
	}))
	h := newVertexBYOKHarness(t, operator)
	accounts := func(key gatewayVertexKey, project string) map[string]any {
		return map[string]any{"vertex": []map[string]any{vertexBYOKAccount(t, key, project, "global")}}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	blockedResult := startGatewayVertexRequest(vertexBYOKRequest(t, ctx, h, true, accounts(blocked, "blocked-project")))
	awaitVertexBYOK(t, tokenStarted, "blocked token exchange")
	survivorAccounts := accounts(survivor, "survivor-project")
	survivorResult := startGatewayVertexRequest(vertexBYOKRequest(t, t.Context(), h, true, survivorAccounts))
	awaitVertexBYOK(t, streamStarted, "independent stream")
	cancel()
	awaitVertexBYOK(t, tokenCanceled, "cancellation at token response body")
	finish()
	select {
	case result := <-blockedResult:
		assert.True(t, errors.Is(result.err, context.Canceled), "canceled request returned %v", result.err)
	case <-time.After(5 * time.Second):
		t.Fatal("blocked call did not return")
	}
	select {
	case result := <-survivorResult:
		require.NoError(t, result.err)
		assert.Equal(t, http.StatusOK, result.status)
		assert.Contains(t, result.body, "vertex answer")
		assert.Contains(t, result.body, `"type":"finish"`)
	case <-time.After(5 * time.Second):
		t.Fatal("survivor stream did not finish")
	}
	status, body := do(t, vertexBYOKRequest(t, t.Context(), h, false, survivorAccounts))
	require.Equal(t, http.StatusOK, status, body)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{blocked.email, survivor.email, survivor.email}, tokens)
	assert.Equal(t, []string{"Bearer " + survivor.email, "Bearer " + survivor.email}, inference)
}

func TestGateway_VertexBYOKCloseAfterFirstPart(t *testing.T) {
	first := newGatewayVertexKey(t, "first-close@example.test")
	backup := newGatewayVertexKey(t, "backup-close@example.test")
	operator := newGatewayVertexKey(t, "operator-close@example.test")
	nativeReleased, gatewayReturned := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var tokens, inference []string
	useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "oauth2.googleapis.com" {
			issuer := vertexBYOKIssuer(r)
			mu.Lock()
			tokens = append(tokens, issuer)
			mu.Unlock()
			if issuer != first.email || !first.assertRequest(t, r) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, issuer)
			return
		}
		auth := r.Header.Get("Authorization")
		mu.Lock()
		inference = append(inference, auth)
		mu.Unlock()
		if !assert.Equal(t, "Bearer "+first.email, auth) || !assert.Contains(t, r.URL.Path, "/projects/first-close-project/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		initial, _, _ := strings.Cut(gatewayVertexStream, "\n\n")
		_, _ = fmt.Fprint(w, initial+"\n\n")
		assert.NoError(t, http.NewResponseController(w).Flush())
		<-r.Context().Done()
		close(nativeReleased)
	}))
	h := newVertexBYOKHarness(t, operator)
	frontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(gatewayReturned)
		h.served.Handler().ServeHTTP(w, r)
	}))
	defer frontend.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	accounts := map[string]any{"vertex": []map[string]any{
		vertexBYOKAccount(t, first, "first-close-project", "global"),
		vertexBYOKAccount(t, backup, "backup-close-project", "global"),
	}}
	req := vertexBYOKRequest(t, ctx, h, true, accounts)
	req.URL.Host = strings.TrimPrefix(frontend.URL, "http://")
	resp, err := frontend.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(line, "data: "), line)
	var part struct {
		Type string `json:"type"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &part))
	require.Equal(t, "stream-start", part.Type)
	line, err = reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "\n", line)
	select {
	case <-nativeReleased:
		t.Fatal("native response was already released before the downstream close")
	default:
	}
	require.NoError(t, resp.Body.Close())
	awaitVertexBYOK(t, nativeReleased, "native stream release after downstream body close")
	awaitVertexBYOK(t, gatewayReturned, "Gateway handler settled after downstream body close")
	require.NoError(t, ctx.Err())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{first.email}, tokens)
	assert.Equal(t, []string{"Bearer " + first.email}, inference)
}

func awaitVertexBYOK(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func newVertexBYOKHarness(t *testing.T, operator gatewayVertexKey) *harness {
	t.Helper()
	return newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{routeDeadline: 8 * time.Second, env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(gatewayVertexCatalog, "us-east5", "service-account", "    serviceAccountKeyEnv: OPERATOR_VERTEX_KEY\n"),
		"OPERATOR_VERTEX_KEY":     operator.doc,
	}})
}

func vertexBYOKAccount(t *testing.T, key gatewayVertexKey, project, location string) map[string]any {
	t.Helper()
	var doc struct {
		Key string `json:"private_key"`
	}
	require.NoError(t, json.Unmarshal([]byte(key.doc), &doc))
	return map[string]any{
		"project": project, "location": location,
		"googleCredentials": map[string]string{"clientEmail": key.email, "privateKey": doc.Key},
	}
}

func vertexBYOKRequest(t *testing.T, ctx context.Context, h *harness, stream bool, byok map[string]any) *http.Request {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(unaryBody), &body))
	body["providerOptions"] = map[string]any{"gateway": map[string]any{"byok": byok}}
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	user := session(h.host.AddSession(types.TypeUser, "vertex-byok-user", testNamespace))
	r := languageRequest(t, ctx, h.url("language-model"), string(encoded), stream, user)
	r.Header.Set(providerv4.HeaderModelID, vertexBYOKModel)
	return r
}

func vertexBYOKIssuer(r *http.Request) string {
	if r.ParseForm() != nil {
		return ""
	}
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		return ""
	}
	claims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var value struct {
		Issuer string `json:"iss"`
	}
	if json.Unmarshal(claims, &value) != nil {
		return ""
	}
	return value.Issuer
}
