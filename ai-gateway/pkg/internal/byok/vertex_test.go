package byok

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

var _ provider.LanguageModel = vertexCandidate{}

func TestDecodeRequest_VertexAccountControls(t *testing.T) {
	fixture := vertexTestAccount(t)
	key, err := json.Marshal(fixture.GoogleCredentials.PrivateKey)
	require.NoError(t, err)
	const endpoint = "https://listed.test/api"
	endpoints, err := outbound.ParseCustomEndpoints(endpoint)
	require.NoError(t, err)
	accountJSON := func(extra, extraCredentials string) string {
		return `{"PROJECT":"fixture-project","location":"global","googleCredentials":{"CLIENTEMAIL":"fixture@example.test","privateKey":` + string(key) + extraCredentials + `}` + extra + `}`
	}
	for _, tc := range []struct {
		name, accounts string
		rejected       bool
	}{
		{"additive fields are inert", `"vertex":[` + accountJSON(`,"unknown":{"tokenUri":"outer-additive"}`, `,"extra":{"token_uri":"inner-additive"}`) + `]`, false},
		{"inactive controls", `"vertex":[` + accountJSON(`,"apiKey":"","baseURL":null,"modelMappings":[]`, `,"tokenUri":null`) + `]`, false},
		{"listed baseURL is not Vertex authorization", `"vertex":[` + accountJSON(`,"baseURL":"`+endpoint+`"`, "") + `]`, true},
		{"explicit operator auth cannot select ADC", `"vertex":[` + accountJSON(`,"auth":"deployment-identity"`, "") + `]`, true},
		{"explicit conflicting API key", `"vertex":[` + accountJSON(`,"apiKey":"private-fixture-marker"`, "") + `]`, true},
		{"token endpoint even if built-in", `"vertex":[` + accountJSON("", `,"token_uri":"https://oauth2.googleapis.com/token"`) + `]`, true},
		{"different OAuth endpoint", `"vertex":[` + accountJSON("", `,"tokenUri":"https://private-fixture-marker.test/token"`) + `]`, true},
		{"malformed earlier Vertex entry", `"vertex":[{"project":7}],"vertex":[` + accountJSON("", "") + `]`, true},
		{"malformed earlier direct entry", `"anthropic":[{"apiKey":7}],"anthropic":[{"apiKey":"dummy"}],"vertex":[` + accountJSON("", "") + `]`, true},
		{"provider key is case sensitive", `"Vertex":[` + accountJSON("", "") + `]`, true},
		{"missing Google key cannot use process identity", `"vertex":[{"project":"fixture-project","location":"global"}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := decodeListed("vertex/anthropic/native/model", json.RawMessage(`{"byok":{`+tc.accounts+`}}`), endpoints)
			if tc.rejected {
				require.ErrorIs(t, err, ErrInvalidRequest)
				assert.NotContains(t, err.Error(), "private-fixture-marker")
				assert.NotContains(t, err.Error(), endpoint)
				return
			}
			require.NoError(t, err)
			require.Len(t, request.Destinations, 1)
			dest := request.Destinations[0]
			assert.Equal(t, "native/model", dest.Model)
			assert.Equal(t, "vertex/anthropic/native/model", dest.Selector())
			require.Len(t, dest.Accounts, 1)
			var safeDoc map[string]string
			require.NoError(t, json.Unmarshal([]byte(dest.Accounts[0].vertex.ServiceAccountKey), &safeDoc))
			assert.Len(t, safeDoc, 4)
			assert.Equal(t, "fixture@example.test", safeDoc["client_email"])
			assert.Equal(t, vertexTokenEndpoint, safeDoc["token_uri"])
			assert.Equal(t, "service_account", safeDoc["type"])
			assert.True(t, safeDoc["private_key"] == fixture.GoogleCredentials.PrivateKey)
		})
	}
}

func TestVertexCandidate_FixedDestinationsAndHeaders(t *testing.T) {
	fixture := vertexTestAccount(t)
	for _, tc := range []struct {
		location, host string
		redirectToken  bool
		rejectHeader   bool
	}{
		{location: "us", host: "aiplatform.us.rep.googleapis.com"},
		{location: "eu", host: "aiplatform.eu.rep.googleapis.com"},
		{location: "global", host: "aiplatform.googleapis.com", redirectToken: true},
		{location: "global", host: "aiplatform.googleapis.com", rejectHeader: true},
	} {
		t.Run(fmt.Sprintf("%s/redirectToken=%t/rejectHeader=%t", tc.location, tc.redirectToken, tc.rejectHeader), func(t *testing.T) {
			fixture := fixture
			fixture.Location = tc.location
			wire, err := json.Marshal(map[string]any{"byok": map[string][]vertexRequestAccount{"vertex": {fixture}}})
			require.NoError(t, err)
			var token, inference, redirects atomic.Int32
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Body != nil {
					_ = r.Body.Close()
				}
				switch r.URL.Host {
				case "oauth2.googleapis.com":
					token.Add(1)
					assert.Equal(t, "/token", r.URL.Path)
					if !tc.redirectToken {
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"fixture-bearer","token_type":"Bearer","expires_in":3600}`)), Request: r}, nil
					}
				case tc.host:
					inference.Add(1)
					assert.Equal(t, "Bearer fixture-bearer", r.Header.Get("Authorization"))
					assert.Equal(t, "ordinary", r.Header.Get("X-Request-Tag"))
					assert.Empty(t, r.URL.RawQuery)
					assert.Contains(t, r.URL.EscapedPath(), "/projects/fixture-project/locations/"+tc.location+"/publishers/anthropic/models/unknown%2Fmodel@latest:rawPredict")
				default:
					redirects.Add(1)
				}
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://redirect-fixture.invalid"}}, Body: http.NoBody, Request: r}, nil
			})}
			options := provider.CallOptions{Prompt: []provider.Message{provider.UserText("fixture")}, Headers: map[string]string{"X-Request-Tag": "ordinary"}}
			if tc.rejectHeader {
				options.Headers["x-GooG-uSEr-pRoJEct"] = "different-account"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			model := newTestModel(t, "vertex/anthropic/unknown/model", wire, client)
			require.Error(t, invokeTestModel(ctx, model, false, options))
			assert.Zero(t, redirects.Load())
			if tc.rejectHeader {
				assert.Zero(t, token.Load())
			} else {
				assert.EqualValues(t, 1, token.Load())
			}
			if tc.redirectToken || tc.rejectHeader {
				assert.Zero(t, inference.Load())
			} else {
				assert.EqualValues(t, 1, inference.Load())
			}
		})
	}
}

func TestVertexExchangeError_NestedTimeout(t *testing.T) {
	const target = "https://oauth2.googleapis.com/synthetic-private-target"
	marked := &url.Error{Op: "Post", URL: target, Err: fmt.Errorf("%w: %w", anthropic.ErrVertexTokenSource, os.ErrDeadlineExceeded)}
	require.False(t, marked.Timeout())
	require.NotErrorIs(t, marked, context.DeadlineExceeded)
	got := vertexExchangeError(t.Context(), marked)
	require.ErrorIs(t, got, context.DeadlineExceeded)
	assert.Equal(t, execution.CategoryTimeout, execution.ClassifyProvider(got))
	assert.True(t, execution.FallbackDecider(got))
	assert.NotContains(t, got.Error(), target)
	assert.Nil(t, errors.Unwrap(got))
}

func TestVertexAccount_ExchangeErrorsBeforeFallbackObservation(t *testing.T) {
	const secret = "oauth-private-source-marker"
	const model = "claude-sonnet-4-6"
	for _, tc := range []struct {
		name                           string
		oauthStatus, modelStatus       int
		oauthCode, oauthMember         string
		retry, opaqueTransport, native bool
	}{
		{name: "invalid grant", oauthStatus: http.StatusBadRequest, oauthCode: "invalid_grant", retry: true},
		{name: "case variant member is not the OAuth discriminator", oauthStatus: http.StatusBadRequest, oauthMember: "Error", oauthCode: "invalid_grant"},
		{name: "case variant value is not invalid_grant", oauthStatus: http.StatusBadRequest, oauthCode: "INVALID_GRANT"},
		{name: "case variant member does not defeat transient status", oauthStatus: http.StatusServiceUnavailable, oauthMember: "ERROR", oauthCode: "invalid_grant", retry: true},
		{name: "OAuth service unavailable", oauthStatus: http.StatusServiceUnavailable, oauthCode: "temporarily_unavailable", retry: true},
		{name: "OAuth 400 with invalid grant only in description", oauthStatus: http.StatusBadRequest, oauthCode: "invalid_request"},
		{name: "Opaque token transport failure", opaqueTransport: true},
		{name: "Unmarked native inference refusal", oauthStatus: http.StatusOK, modelStatus: http.StatusUnauthorized, native: true},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				var token, inference, backup atomic.Int32
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					defer func() { assert.NoError(t, r.Body.Close()) }()
					status, body := http.StatusBadRequest, ""
					switch r.URL.Host {
					case "oauth2.googleapis.com":
						token.Add(1)
						if tc.opaqueTransport {
							return nil, errors.New(secret)
						}
						status = tc.oauthStatus
						member := tc.oauthMember
						if member == "" {
							member = "error"
						}
						body = fmt.Sprintf(`{%q:%q,"error_description":%q}`, member, tc.oauthCode, "invalid_grant "+secret)
						if tc.native {
							body = `{"access_token":"dummy-access-token","token_type":"Bearer","expires_in":3600}`
						}
					case "aiplatform.googleapis.com":
						inference.Add(1)
						status = tc.modelStatus
						body = `{"type":"error","error":{"type":"authentication_error","message":"native invalid_grant control"}}`
					case "api.anthropic.com":
						backup.Add(1)
						status = http.StatusUnauthorized
						body = `{"type":"error","error":{"type":"authentication_error","message":"direct backup refused"}}`
					default:
						t.Errorf("unexpected outbound URI host: %s", r.URL.Host)
					}
					return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
				})}
				encoded, err := json.Marshal(map[string]any{
					"byok":   map[string]any{"vertex": []any{vertexTestAccount(t)}, "anthropic": []any{map[string]string{"apiKey": "dummy-direct-key"}}},
					"models": []string{"anthropic/backup"},
				})
				require.NoError(t, err)
				chain := newTestModel(t, "vertex/anthropic/"+model, encoded, client)
				var attempts []fallback.Attempt
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				ctx = fallback.WithAttemptObserver(ctx, func(_ context.Context, got fallback.Attempt) { attempts = append(attempts, got) })
				require.Error(t, invokeTestModel(ctx, chain, stream, provider.CallOptions{Prompt: []provider.Message{provider.UserText("fixture")}}))
				assert.EqualValues(t, 1, token.Load())
				if tc.retry {
					assert.EqualValues(t, 1, backup.Load())
					require.Len(t, attempts, 2)
				} else {
					assert.Zero(t, backup.Load())
					require.Len(t, attempts, 1)
				}
				assert.Equal(t, "vertex", attempts[0].Provider)
				assert.Equal(t, model, attempts[0].ModelID)
				assert.Equal(t, tc.retry, attempts[0].WillFallback)
				for _, got := range []error{attempts[0].Err, attempts[0].SourceErr} {
					require.Error(t, got)
					assert.NotContains(t, got.Error(), secret)
					assert.NotErrorIs(t, got, anthropic.ErrVertexTokenSource)
					if tc.native {
						assert.Equal(t, &execution.Failure{Message: "native invalid_grant control", Type: "authentication_error", StatusCode: http.StatusUnauthorized}, execution.Summary(got))
					} else {
						assert.Equal(t, &execution.Failure{Message: "upstream token exchange failed"}, execution.Summary(got))
						assert.Nil(t, errors.Unwrap(got))
					}
				}
				if tc.native {
					assert.EqualValues(t, 1, inference.Load())
				} else {
					assert.Zero(t, inference.Load())
				}
			})
		}
	}
}

func TestVertexAccountRejection_TypedCodeAndExactRawMember(t *testing.T) {
	for _, tc := range []struct {
		name, typedCode, body string
		want                  bool
	}{
		{name: "typed code", typedCode: "invalid_grant", want: true},
		{name: "typed disagreement", typedCode: "invalid_request", body: `{"error":"invalid_grant"}`},
		{name: "exact key wins over unrelated case variant", body: `{"error":"invalid_request","Error":"invalid_grant"}`},
		{name: "exact invalid grant remains eligible", body: `{"error":"invalid_grant","ERROR":"invalid_request"}`, want: true},
		{name: "nonstring", body: `{"error":["invalid_grant"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &oauth2.RetrieveError{ErrorCode: tc.typedCode, Body: []byte(tc.body)}
			assert.Equal(t, tc.want, isVertexAccountRejection(err))
		})
	}
}

func vertexTestAccount(t *testing.T) vertexRequestAccount {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return vertexRequestAccount{Project: "fixture-project", Location: "global", GoogleCredentials: vertexRequestCredentials{ClientEmail: "fixture@example.test", PrivateKey: string(encoded)}}
}
