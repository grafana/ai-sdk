package gateway

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gatewayVertexCatalog = `providers:
  gcp:
    type: vertex
    project: gateway-test-project
    location: %s
    auth: %s
%smodels:
  canonical:
    name: Configured Claude
    primary: {provider: gcp, publisher: anthropic, model: claude-sonnet-4-6}
    aliases: [assistant]
`

func TestGateway_OperatorVertex(t *testing.T) {
	key := newGatewayVertexKey(t, "key@example.test")
	adc := newGatewayVertexKey(t, "deployment@example.test")
	adcFile := filepath.Join(t.TempDir(), "adc.json")
	require.NoError(t, os.WriteFile(adcFile, []byte(adc.doc), 0o600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adcFile)
	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "")
	t.Setenv("ANTHROPIC_API_KEY", "wrong-anthropic-credential")
	for _, tc := range []struct {
		name, mode, location, keyRef, host string
		identity                           gatewayVertexKey
		fail                               bool
	}{
		{"explicit key despite competing ADC", "service-account", "us-east5", "    serviceAccountKeyEnv: OPERATOR_VERTEX_KEY\n", "us-east5-aiplatform.googleapis.com", key, false},
		{"explicit deployment identity", "deployment-identity", "global", "", "aiplatform.googleapis.com", adc, false},
		{"token rejection is safe", "service-account", "us-east5", "    serviceAccountKeyEnv: OPERATOR_VERTEX_KEY\n", "us-east5-aiplatform.googleapis.com", key, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tokenCalls, modelCalls atomic.Int32
			useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Host {
				case "oauth2.googleapis.com":
					tokenCalls.Add(1)
					if !tc.identity.assertRequest(t, r) {
						http.Error(w, "fixture assertion invalid", http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					if tc.fail {
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = fmt.Fprint(w, `{"error":"invalid_grant","error_description":"oauth-body-secret-marker"}`)
						return
					}
					_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, tc.identity.email)
				case tc.host:
					modelCalls.Add(1)
					assert.Equal(t, "Bearer "+tc.identity.email, r.Header.Get("Authorization"))
					assert.Empty(t, r.Header.Get("X-Api-Key"))
					assert.Empty(t, r.Header.Get("Anthropic-Version"))
					assert.Empty(t, r.URL.RawQuery)
					var body map[string]any
					if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
						http.Error(w, "invalid inference body", http.StatusBadRequest)
						return
					}
					assert.Equal(t, "vertex-2023-10-16", body["anthropic_version"])
					assert.NotContains(t, body, "model")
					base := "/v1/projects/gateway-test-project/locations/" + tc.location + "/publishers/anthropic/models/claude-sonnet-4-6:"
					if body["stream"] == true {
						assert.Equal(t, base+"streamRawPredict", r.URL.Path)
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = fmt.Fprint(w, gatewayVertexStream)
						return
					}
					assert.Equal(t, base+"rawPredict", r.URL.Path)
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"id":"msg_vertex","type":"message","role":"assistant","model":"actual-vertex-model","content":[{"type":"text","text":"vertex answer"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`)
				default:
					t.Errorf("unexpected fixture host %q", r.Host)
					http.Error(w, "unexpected fixture authority", http.StatusBadRequest)
				}
			}))
			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{routeDeadline: 5 * time.Second, env: map[string]string{
				"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(gatewayVertexCatalog, tc.location, tc.mode, tc.keyRef),
				"OPERATOR_VERTEX_KEY":     key.doc,
			}})
			allowed := accessToken(h.serviceToken(t, testInternalService))
			denied := accessToken(h.serviceToken(t, "unlisted-service"))
			status, config := do(t, discoveryRequest(t, h.url("config"), allowed))
			require.Equal(t, http.StatusOK, status, config)
			assert.Contains(t, config, `"aliases":["assistant"]`)
			assert.Contains(t, config, `"provider":"vertex"`)
			for _, secret := range []string{"gateway-test-project", "OPERATOR_VERTEX_KEY", tc.identity.email, "PRIVATE KEY"} {
				assert.NotContains(t, config, secret)
			}
			status, _ = do(t, discoveryRequest(t, h.url("config"), denied))
			assert.Equal(t, http.StatusForbidden, status)
			for _, id := range []string{"gcp/claude-sonnet-4-6", "gcp/anthropic/claude-sonnet-4-6"} {
				status, body := do(t, catalogLanguageRequest(t, h.url("language-model"), id, unaryBody, false, allowed))
				assert.Equal(t, http.StatusNotFound, status, body)
				assert.Contains(t, body, `"code":"model_not_found"`)
			}
			assert.Zero(t, tokenCalls.Load())
			assert.Zero(t, modelCalls.Load())

			for _, stream := range []bool{false, true} {
				r := languageRequest(t, t.Context(), h.url("language-model"), unaryBody, stream, allowed)
				r.Header.Set(providerv4.HeaderModelID, "assistant")
				status, body := do(t, r)
				if tc.fail {
					assert.Equal(t, http.StatusBadGateway, status)
					assert.Contains(t, body, "upstream token exchange failed")
					assert.NotContains(t, body, "oauth-body-secret-marker")
					assert.NotContains(t, h.logs.String(), "oauth-body-secret-marker")
					continue
				}
				require.Equal(t, http.StatusOK, status, body)
				assert.Contains(t, body, "actual-vertex-model")
				assert.Contains(t, body, "vertex answer")
				if stream {
					assert.Contains(t, body, `"type":"finish"`)
				}
			}
			if tc.fail {
				assert.EqualValues(t, 2, tokenCalls.Load())
				assert.Zero(t, modelCalls.Load())
			} else {
				assert.EqualValues(t, 1, tokenCalls.Load())
				assert.EqualValues(t, 2, modelCalls.Load())
			}
		})
	}
}

func TestGateway_OperatorVertexKeySummaryProtection(t *testing.T) {
	active := newGatewayVertexKey(t, "active@example.test")
	unused := newGatewayVertexKey(t, "unused@example.test")
	privateKey := func(key gatewayVertexKey) string {
		var doc struct {
			Key string `json:"private_key"`
		}
		require.NoError(t, json.Unmarshal([]byte(key.doc), &doc))
		require.NotEmpty(t, doc.Key)
		return doc.Key
	}
	const unrelated = "keep gateway-test-project active@example.test unchanged"
	activePEM, unusedPEM := privateKey(active), privateKey(unused)
	message := fmt.Sprintf("active=%s private=%s unused=%s private=%s; %s", active.doc, activePEM, unused.doc, unusedPEM, unrelated)
	const protected = "active=[REDACTED] private=[REDACTED] unused=[REDACTED] private=[REDACTED]; " + unrelated
	var tokenCalls, modelCalls atomic.Int32
	useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "oauth2.googleapis.com" {
			tokenCalls.Add(1)
			if !active.assertRequest(t, r) {
				http.Error(w, "fixture assertion invalid", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"access_token":"dummy-model-token","token_type":"Bearer","expires_in":3600}`)
			return
		}
		modelCalls.Add(1)
		assert.Equal(t, "Bearer dummy-model-token", r.Header.Get("Authorization"))
		switch r.Header.Get("X-Test-Case") {
		case "overload":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"overloaded_error","message":%q}}`, message)
		case "committed":
			w.Header().Set("Content-Type", "text/event-stream")
			start, finish, _ := strings.Cut(gatewayVertexStream, "event: message_delta\n")
			_, _ = fmt.Fprintf(w, "%sevent: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":%q}}\n\nevent: message_delta\n%s", start, message, finish)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"authentication_error","message":%q}}`, message)
		}
	}))
	var backupCalls atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, unaryMessage)
	}))
	t.Cleanup(backup.Close)
	catalog := fmt.Sprintf(gatewayVertexCatalog, "global", "service-account", "    serviceAccountKeyEnv: ACTIVE_VERTEX_KEY\n")
	catalog = strings.Replace(catalog, "models:\n", fmt.Sprintf(`  unused:
    type: vertex
    project: unused-project
    location: global
    auth: service-account
    serviceAccountKeyEnv: UNUSED_VERTEX_KEY
  backup:
    type: anthropic
    apiKeyEnv: ANTHROPIC_SECRET
    baseURL: %s
models:
`, backup.URL), 1)
	catalog += "    fallback: [{provider: backup, model: fallback-model}]\n"
	h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{routeDeadline: 5 * time.Second, env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": catalog, "ACTIVE_VERTEX_KEY": active.doc, "UNUSED_VERTEX_KEY": unused.doc,
	}})
	auth := accessToken(h.serviceToken(t, testInternalService))
	request := func(mode string, streaming bool) *http.Request {
		body := strings.TrimSuffix(unaryBody, "}") + fmt.Sprintf(`,"headers":{"X-Test-Case":%q},"includeRawChunks":%t}`, mode, streaming)
		r := languageRequest(t, t.Context(), h.url("language-model"), body, streaming, auth)
		r.Header.Set(providerv4.HeaderModelID, "assistant")
		return r
	}
	for _, tc := range []struct {
		mode                 string
		status, nativeStatus int
		attempts             int
	}{
		{"unauthorized", http.StatusFailedDependency, http.StatusUnauthorized, 1},
		{"overload", http.StatusOK, http.StatusServiceUnavailable, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			status, body := do(t, request(tc.mode, false))
			require.Equal(t, tc.status, status)
			var envelope struct {
				Metadata struct {
					Gateway struct {
						Execution execution.Overview `json:"execution"`
					} `json:"gateway"`
				} `json:"providerMetadata"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &envelope))
			attempts := envelope.Metadata.Gateway.Execution.Attempts
			require.Len(t, attempts, tc.attempts)
			assert.Equal(t, "gcp", attempts[0].ProviderInstance)
			require.NotNil(t, attempts[0].Error)
			assert.True(t, attempts[0].Error.Message == protected, "summary must replace only the four credential literals")
			assert.Equal(t, tc.nativeStatus, attempts[0].Error.StatusCode)
			if tc.attempts == 2 {
				assert.Equal(t, "backup", attempts[1].ProviderInstance)
			}
		})
	}

	status, body := do(t, request("committed", true))
	require.Equal(t, http.StatusOK, status)
	var rawSeen, summarySeen bool
	for line := range strings.SplitSeq(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var frame struct {
			Type string `json:"type"`
			Raw  struct {
				Error struct{ Message string } `json:"error"`
			} `json:"rawValue"`
			Error struct {
				Data struct {
					NativeError *execution.Failure `json:"nativeError"`
				} `json:"data"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(data), &frame))
		if frame.Type == "raw" && frame.Raw.Error.Message != "" {
			rawSeen = true
			assert.True(t, frame.Raw.Error.Message == message, "opted-in native source must remain unchanged")
		}
		if current := frame.Error.Data.NativeError; current != nil {
			summarySeen = true
			assert.True(t, current.Message == protected, "event-local summary must replace only the four credential literals")
			assert.Equal(t, "overloaded_error", current.Type)
			assert.Equal(t, 529, current.StatusCode)
		}
	}
	assert.True(t, rawSeen, "fixture must deliver the raw native error")
	assert.True(t, summarySeen, "fixture must deliver the event-local summary")
	assert.EqualValues(t, 1, tokenCalls.Load())
	assert.EqualValues(t, 3, modelCalls.Load())
	assert.EqualValues(t, 1, backupCalls.Load())
}

func TestGateway_OperatorVertexCanceledWaiterDoesNotPoisonSurvivor(t *testing.T) {
	identity := newGatewayVertexKey(t, "waiter@example.test")
	adc := filepath.Join(t.TempDir(), "adc.json")
	require.NoError(t, os.WriteFile(adc, []byte(identity.doc), 0o600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	for _, tc := range []struct{ mode, keyRef string }{
		{"service-account", "    serviceAccountKeyEnv: OPERATOR_VERTEX_KEY\n"},
		{"deployment-identity", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			tokenStarted := make(chan struct{})
			tokenFinished := make(chan struct{})
			tokenCanceled := make(chan struct{}, 1)
			releaseToken := make(chan struct{})
			release := sync.OnceFunc(func() { close(releaseToken) })
			defer release()
			var tokenCalls, modelCalls atomic.Int32
			seen := make(chan string, 2)
			useNativeVertexHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Host == "oauth2.googleapis.com" {
					if tokenCalls.Add(1) != 1 || !identity.assertRequest(t, r) {
						t.Error("unexpected second exchange or invalid token assertion")
						http.Error(w, "invalid token exchange", http.StatusBadRequest)
						return
					}
					defer close(tokenFinished)
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"access_token":`)
					if !assert.NoError(t, http.NewResponseController(w).Flush()) {
						return
					}
					close(tokenStarted)
					select {
					case <-releaseToken:
						_, _ = fmt.Fprintf(w, `%q,"token_type":"Bearer","expires_in":3600}`, identity.email)
					case <-r.Context().Done():
						tokenCanceled <- struct{}{}
					}
					return
				}
				modelCalls.Add(1)
				select {
				case seen <- r.Header.Get("X-Test-Attempt"):
				default:
					t.Error("unexpected additional model call")
				}
				assert.Equal(t, "Bearer "+identity.email, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, gatewayVertexStream)
			}))
			h := newHarnessWithOptions(t, platformhost.TopologyCloud, harnessOptions{routeDeadline: 5 * time.Second, env: map[string]string{
				"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(gatewayVertexCatalog, "global", tc.mode, tc.keyRef),
				"OPERATOR_VERTEX_KEY":     identity.doc,
			}})
			auth := accessToken(h.serviceToken(t, testInternalService))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			prepare := func(ctx context.Context, identifier string, stream bool) *http.Request {
				body := strings.TrimSuffix(unaryBody, "}") + fmt.Sprintf(`,"headers":{"X-Test-Attempt":%q}}`, identifier)
				req := languageRequest(t, ctx, h.url("language-model"), body, stream, auth)
				req.Header.Set(providerv4.HeaderModelID, "assistant")
				return req
			}
			first := startGatewayVertexRequest(prepare(ctx, "canceled", false))
			select {
			case <-tokenStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("first caller did not reach token exchange")
			}
			second := startGatewayVertexRequest(prepare(t.Context(), "survivor", true))
			cancel()
			select {
			case outcome := <-first:
				require.ErrorIs(t, outcome.err, context.Canceled)
			case <-time.After(2 * time.Second):
				t.Fatal("canceled caller did not return")
			}
			require.Eventually(t, func() bool {
				return strings.Contains(h.logs.String(), `"msg":"http request completed","route":"language_model"`)
			}, 2*time.Second, 10*time.Millisecond, "plugin must complete the canceled handler before the token body is released")
			assert.EqualValues(t, 1, tokenCalls.Load())
			assert.Zero(t, modelCalls.Load())
			select {
			case <-tokenFinished:
				t.Fatal("token exchange stopped when only one caller was canceled")
			default:
			}
			release()
			select {
			case outcome := <-second:
				require.NoError(t, outcome.err)
				require.Equal(t, http.StatusOK, outcome.status, outcome.body)
				assert.Contains(t, outcome.body, "vertex answer")
				assert.Contains(t, outcome.body, `"type":"finish"`)
			case <-time.After(2 * time.Second):
				t.Fatal("survivor did not finish")
			}
			require.Len(t, seen, 1)
			assert.Equal(t, "survivor", <-seen)
			assert.EqualValues(t, 1, tokenCalls.Load())
			assert.EqualValues(t, 1, modelCalls.Load())
			assert.Empty(t, tokenCanceled)
		})
	}
}

type gatewayVertexOutcome struct {
	status int
	body   string
	err    error
}

func startGatewayVertexRequest(r *http.Request) <-chan gatewayVertexOutcome {
	done := make(chan gatewayVertexOutcome, 1)
	go func() {
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			done <- gatewayVertexOutcome{err: err}
			return
		}
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		done <- gatewayVertexOutcome{status: response.StatusCode, body: string(body), err: err}
	}()
	return done
}

const gatewayVertexStream = `event: message_start
data: {"type":"message_start","message":{"id":"msg_vertex","type":"message","role":"assistant","model":"actual-vertex-model","content":[],"usage":{"input_tokens":2,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"vertex answer"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`

type gatewayVertexKey struct {
	email, doc string
	public     *rsa.PublicKey
}

func newGatewayVertexKey(t *testing.T, email string) gatewayVertexKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	doc, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": email,
		"token_uri": "https://oauth2.googleapis.com/token", "private_key": string(keyPEM),
	})
	require.NoError(t, err)
	return gatewayVertexKey{email: email, doc: string(doc), public: &key.PublicKey}
}

func (k gatewayVertexKey) assertRequest(t *testing.T, r *http.Request) bool {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != "/token" || r.ParseForm() != nil {
		t.Error("unexpected fixture token request")
		return false
	}
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Error("missing fixture JWT assertion")
		return false
	}
	claimsJSON, claimErr := base64.RawURLEncoding.DecodeString(parts[1])
	sig, sigErr := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	var claims struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Scope    string `json:"scope"`
	}
	if claimErr != nil || sigErr != nil || json.Unmarshal(claimsJSON, &claims) != nil || rsa.VerifyPKCS1v15(k.public, crypto.SHA256, digest[:], sig) != nil {
		t.Error("invalid fixture JWT assertion or signature")
		return false
	}
	return assert.Equal(t, k.email, claims.Issuer) &&
		assert.Equal(t, "https://oauth2.googleapis.com/token", claims.Audience) &&
		assert.Equal(t, "https://www.googleapis.com/auth/cloud-platform", claims.Scope)
}

func TestNew_RejectsVertexPublisherBeforeCredentials(t *testing.T) {
	for _, publisher := range []string{"", "publisher: null, ", "publisher: google, "} {
		t.Run(publisher, func(t *testing.T) {
			using := newStartupEnvironment(t, "https://provider.example")
			document := fmt.Sprintf(gatewayVertexCatalog, "global", "service-account", "    serviceAccountKeyEnv: VERTEX_KEY\n")
			using.values["GF_PLUGIN_MODEL_CATALOG"] = strings.Replace(document, "publisher: anthropic, ", publisher, 1)
			gw, _, err := using.start(t)
			require.ErrorContains(t, err, ".primary.publisher")
			assert.Nil(t, gw)
		})
	}
}

func TestNew_ValidatesUnreferencedVertexKey(t *testing.T) {
	const provider = `  unused-google:
    type: vertex
    project: test-project
    location: global
    auth: service-account
    serviceAccountKeyEnv: UNUSED_VERTEX_KEY
`
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	valid := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	for _, tc := range []struct{ name, pem string }{
		{name: "canonical token URI does not excuse malformed key", pem: "pem-secret-marker"},
		{name: "valid unused Vertex key", pem: string(valid)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			using := newStartupEnvironment(t, "https://provider.example")
			using.values["GF_PLUGIN_MODEL_CATALOG"] = strings.Replace(using.values["GF_PLUGIN_MODEL_CATALOG"], "models:\n", provider+"models:\n", 1)
			credentials, err := json.Marshal(map[string]string{
				"type": "service_account", "client_email": "fixture@example.test",
				"token_uri": "https://oauth2.googleapis.com/token", "private_key": tc.pem,
			})
			require.NoError(t, err)
			using.values["UNUSED_VERTEX_KEY"] = string(credentials)
			gw, logs, err := using.start(t)
			if tc.pem != string(valid) {
				require.ErrorContains(t, err, `validating Vertex provider "unused-google" service-account key failed`)
				assert.Nil(t, gw)
				assert.NotContains(t, err.Error(), "pem-secret-marker")
				assert.NotContains(t, logs, "pem-secret-marker")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, gw)
			assert.NotContains(t, logs, tc.pem)
		})
	}
}
