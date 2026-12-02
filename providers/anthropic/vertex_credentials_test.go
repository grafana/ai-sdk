package anthropic

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	fakeTokenURL    = "https://oauth2.vertex.test/token"
	fakeVertexEmail = "gateway@key-project.iam.gserviceaccount.com"
)

type fakeVertexRequest struct {
	url     string
	headers http.Header
	body    string
}

// fakeVertex answers the token endpoint and Vertex rawPredict through one
// transport, so tests see every request the configured client sends.
type fakeVertex struct {
	mu       sync.Mutex
	tokens   []fakeVertexRequest
	requests []fakeVertexRequest
}

func (f *fakeVertex) RoundTrip(request *http.Request) (*http.Response, error) {
	defer func() { _ = request.Body.Close() }()
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	captured := fakeVertexRequest{url: request.URL.String(), headers: request.Header.Clone(), body: string(body)}
	switch captured.url {
	case fakeTokenURL, google.JWTTokenURL:
		f.tokens = append(f.tokens, captured)
		return jsonResponse(request, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`), nil
	default:
		f.requests = append(f.requests, captured)
		return transportResponse(request, strings.Contains(request.URL.Path, ":streamRawPredict")), nil
	}
}

func jsonResponse(request *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}
}

// serviceAccountKey returns a service account key with a fresh PKCS #8 RSA key,
// with fields replacing the defaults.
func serviceAccountKey(t *testing.T, fields map[string]string) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(key))})
	values := map[string]string{
		"type":           "service_account",
		"project_id":     "key-project",
		"private_key_id": "key-1",
		"private_key":    string(encoded),
		"client_email":   fakeVertexEmail,
		"token_uri":      fakeTokenURL,
	}
	maps.Copy(values, fields)
	raw, err := json.Marshal(values)
	require.NoError(t, err)
	return raw
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func generateHello(t *testing.T, m provider.LanguageModel) *provider.GenerateResult {
	t.Helper()
	result, err := m.DoGenerate(t.Context(), helloCall())
	require.NoError(t, err)
	return result
}

func helloCall() provider.CallOptions {
	return provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}, MaxOutputTokens: new(16)}
}

func assertVertexTokenRequest(t *testing.T, req fakeVertexRequest, email, endpoint string) {
	t.Helper()
	assert.Equal(t, endpoint, req.url)
	values, err := url.ParseQuery(req.body)
	require.NoError(t, err)
	assert.Equal(t, "urn:ietf:params:oauth:grant-type:jwt-bearer", values.Get("grant_type"))
	segments := strings.Split(values.Get("assertion"), ".")
	require.Len(t, segments, 3)
	payload, err := base64.RawURLEncoding.DecodeString(segments[1])
	require.NoError(t, err)
	var claims struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Scope    string `json:"scope"`
	}
	require.NoError(t, json.Unmarshal(payload, &claims))
	assert.Equal(t, email, claims.Issuer)
	assert.Equal(t, endpoint, claims.Audience)
	assert.Equal(t, vertexCloudPlatformScope, claims.Scope)
}

func TestNewVertexWithCredentials(t *testing.T) {
	t.Run("service account authorizes the configured client and ignores the environment", func(t *testing.T) {
		t.Setenv("ANTHROPIC_API_KEY", "hostile-anthropic-key")
		t.Setenv("ANTHROPIC_BASE_URL", "https://hostile.example.test")
		t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/nonexistent/hostile.json")
		fake := &fakeVertex{}
		client := &http.Client{Transport: fake}
		m, err := NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", serviceAccountKey(t, nil),
			WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0)))
		require.NoError(t, err)
		assert.Empty(t, fake.tokens)
		assert.Empty(t, fake.requests)
		result := generateHello(t, m)
		require.Len(t, result.Content, 1)
		assert.Equal(t, "hello", result.Content[0].Text)
		stream, err := m.DoStream(t.Context(), helloCall())
		require.NoError(t, err)
		for range stream.Stream {
		}

		assert.Same(t, fake, client.Transport)
		require.Len(t, fake.tokens, 1)
		assertVertexTokenRequest(t, fake.tokens[0], fakeVertexEmail, fakeTokenURL)
		require.Len(t, fake.requests, 2)
		const route = "https://us-east5-aiplatform.googleapis.com/v1/projects/configured-project/locations/us-east5/publishers/anthropic/models/claude-sonnet-4-5@20250929:"
		assert.Equal(t, route+"rawPredict", fake.requests[0].url)
		assert.Equal(t, route+"streamRawPredict", fake.requests[1].url)
		for i, req := range fake.requests {
			assert.Equal(t, "Bearer vertex-token", req.headers.Get("Authorization"))
			assert.Empty(t, req.headers.Get("X-Api-Key"))
			assert.Empty(t, req.headers.Get("anthropic-version"))
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(req.body), &body))
			assert.NotContains(t, body, "model")
			assert.Equal(t, `"vertex-2023-10-16"`, string(body["anthropic_version"]))
			if i == 0 {
				assert.NotContains(t, body, "stream")
			} else {
				assert.Equal(t, "true", string(body["stream"]))
			}
		}
	})

	t.Run("rejects bad credentials at setup without echoing input", func(t *testing.T) {
		fake := &fakeVertex{}
		for _, tc := range []struct {
			name, want string
			fields     map[string]string
		}{
			{"wrong type", "service_account JSON key", map[string]string{"type": "secret-marker"}},
			{"missing email", "client_email", map[string]string{"client_email": ""}},
			{"blank email", "client_email", map[string]string{"client_email": " \t"}},
			{"bad key", "private_key", map[string]string{"private_key": "secret-marker"}},
			{"relative token URL", "token_uri", map[string]string{"token_uri": "/secret-marker"}},
			{"empty token URL", "token_uri", map[string]string{"token_uri": ""}},
			{"malformed token URL", "token_uri", map[string]string{"token_uri": "https://%zz/secret-marker"}},
			{"plain HTTP token URL", "token_uri", map[string]string{"token_uri": "http://oauth2.vertex.test/secret-marker"}},
			{"token URL with user info", "token_uri", map[string]string{"token_uri": "https://secret-marker@oauth2.vertex.test/token"}},
			{"token URL with fragment", "token_uri", map[string]string{"token_uri": fakeTokenURL + "#secret-marker"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m, err := NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5",
					serviceAccountKey(t, tc.fields), WithHTTPClient(&http.Client{Transport: fake}))
				require.ErrorContains(t, err, tc.want)
				assert.NotContains(t, err.Error(), "secret-marker")
				assert.Nil(t, m)
			})
		}
		for _, key := range [][]byte{nil, []byte(`{"secret-marker":`)} {
			_, err := NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", key,
				WithHTTPClient(&http.Client{Transport: fake}))
			require.ErrorContains(t, err, "service_account JSON key")
			assert.NotContains(t, err.Error(), "secret-marker")
		}
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(serviceAccountKey(t, nil), &fields))
		for _, value := range []string{`null`, `42`, `{"secret-marker":true}`} {
			fields["token_uri"] = json.RawMessage(value)
			key, err := json.Marshal(fields)
			require.NoError(t, err)
			_, err = NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", key,
				WithHTTPClient(&http.Client{Transport: fake}))
			require.ErrorContains(t, err, "token_uri")
			assert.NotContains(t, err.Error(), "secret-marker")
		}
		assert.Empty(t, fake.tokens)
		assert.Empty(t, fake.requests)
	})

	t.Run("minimal key ignores the ambient quota project", func(t *testing.T) {
		t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "ambient-quota-project")
		var fields map[string]string
		require.NoError(t, json.Unmarshal(serviceAccountKey(t, nil), &fields))
		delete(fields, "token_uri")
		delete(fields, "project_id")
		delete(fields, "private_key_id")
		key, err := json.Marshal(fields)
		require.NoError(t, err)

		for _, tc := range []struct {
			name string
			opts []Option
		}{
			{name: "no client"},
			{name: "http.DefaultClient", opts: []Option{WithHTTPClient(http.DefaultClient)}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fake := &fakeVertex{}
				old := http.DefaultTransport
				t.Cleanup(func() { http.DefaultTransport = old })
				http.DefaultTransport = fake
				m, err := NewVertexWithCredentials(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5", key,
					append(tc.opts, WithRequestOptions(option.WithBaseURL("http://127.0.0.1:0"), option.WithMaxRetries(0)))...)
				require.NoError(t, err)
				assert.Empty(t, fake.tokens)
				assert.Empty(t, fake.requests)
				generateHello(t, m)
				require.Len(t, fake.tokens, 1)
				assertVertexTokenRequest(t, fake.tokens[0], fakeVertexEmail, google.JWTTokenURL)
				assert.Empty(t, fake.tokens[0].headers.Get("X-Goog-User-Project"))
				require.Len(t, fake.requests, 1)
				assert.Equal(t, "Bearer vertex-token", fake.requests[0].headers.Get("Authorization"))
				assert.Empty(t, fake.requests[0].headers.Get("X-Goog-User-Project"))
			})
		}
	})

	t.Run("checks the private key encoding", func(t *testing.T) {
		rsaKey := must(rsa.GenerateKey(rand.Reader, 1024))
		ecKey := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
		var undersized *rsa.PrivateKey
		t.Run("generate undersized test key", func(t *testing.T) {
			t.Setenv("GODEBUG", "rsa1024min=0")
			var err error
			undersized, err = rsa.GenerateKey(rand.Reader, 768)
			require.NoError(t, err)
		})
		require.NotNil(t, undersized)
		for _, tc := range []struct {
			name  string
			block *pem.Block
			valid bool
		}{
			{"PKCS #1 RSA", &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}, true},
			{"PKCS #8 RSA", &pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(rsaKey))}, true},
			{"undersized PKCS #1 RSA", &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(undersized)}, false},
			{"undersized PKCS #8 RSA", &pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(undersized))}, false},
			{"PKCS #8 EC", &pem.Block{Type: "PRIVATE KEY", Bytes: must(x509.MarshalPKCS8PrivateKey(ecKey))}, false},
			{"PEM with a garbage body", &pem.Block{Type: "PRIVATE KEY", Bytes: []byte("garbage")}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				key := serviceAccountKey(t, map[string]string{"private_key": string(pem.EncodeToMemory(tc.block))})
				_, err := NewVertexWithCredentials(context.Background(), "us-east5", "configured-project", "claude-sonnet-4-5", key)
				if tc.valid {
					assert.NoError(t, err)
				} else {
					assert.ErrorContains(t, err, "private_key")
				}
			})
		}
	})

	t.Run("requires location and project", func(t *testing.T) {
		for _, tc := range []struct{ location, project string }{{"", "configured-project"}, {"us-east5", ""}} {
			_, err := NewVertexWithCredentials(context.Background(), tc.location, tc.project, "claude-sonnet-4-5", serviceAccountKey(t, nil))
			require.ErrorContains(t, err, "location and project ID are required")
		}
	})
}

func TestNewVertex_WithHTTPClientKeepsAuthorization(t *testing.T) {
	original := vertexGoogleAuth
	t.Cleanup(func() { vertexGoogleAuth = original })
	creds := &google.Credentials{ProjectID: "configured-project", TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "adc-token"})}
	vertexGoogleAuth = func(ctx context.Context, region, project string, _ ...string) option.RequestOption {
		return vertexsdk.WithCredentials(ctx, region, project, creds)
	}
	fake := &fakeVertex{}
	m, err := NewVertex(context.Background(), "us-east5", "configured-project", "claude-sonnet-4-5", WithHTTPClient(&http.Client{Transport: fake}), WithRequestOptions(option.WithMaxRetries(0)))
	require.NoError(t, err)
	generateHello(t, m)
	require.Len(t, fake.requests, 1)
	assert.Equal(t, "Bearer adc-token", fake.requests[0].headers.Get("Authorization"))
}

func TestNewVertex_LocationMustBeOneDNSLabel(t *testing.T) {
	for _, location := range []string{"evil.test/x?", "attacker.example#", "us-east5 ", "us-east5\n", "-us", "us_east5"} {
		t.Run(location, func(t *testing.T) {
			_, err := NewVertexWithCredentials(context.Background(), location, "configured-project", "claude-sonnet-4-5", serviceAccountKey(t, nil))
			require.ErrorContains(t, err, "single DNS label")
			_, err = NewVertex(context.Background(), location, "configured-project", "claude-sonnet-4-5")
			require.ErrorContains(t, err, "single DNS label")
		})
	}
	for _, location := range []string{"us-east5", "global", "us", "eu", "europe-west1"} {
		assert.NoError(t, checkVertexLocation(location), location)
	}
}

func setVertexADCFile(t *testing.T, key []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.json")
	require.NoError(t, os.WriteFile(path, key, 0o600))
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

func TestNewVertex_QuotaProject(t *testing.T) {
	const quota = "deployment-quota"
	setVertexADCFile(t, serviceAccountKey(t, map[string]string{"quota_project_id": "file-quota"}))
	for _, tc := range []struct {
		name, env string
	}{
		{name: "ambient quota", env: quota},
		{name: "no ambient quota"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", tc.env)
			t.Run("SDK default transport", func(t *testing.T) {
				headers := make(chan http.Header, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					headers <- r.Header.Clone()
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, transportMessage)
				}))
				t.Cleanup(server.Close)
				fake := &fakeVertex{}
				ctx := context.WithValue(t.Context(), oauth2.HTTPClient, &http.Client{Transport: fake})
				m, err := NewVertex(ctx, "us-east5", "configured-project", "claude-sonnet-4-5",
					WithRequestOptions(option.WithBaseURL(server.URL), option.WithMaxRetries(0)))
				require.NoError(t, err)
				generateHello(t, m)
				require.Len(t, headers, 1)
				got := <-headers
				assert.Equal(t, tc.env, got.Get("X-Goog-User-Project"))
				assert.Equal(t, "Bearer vertex-token", got.Get("Authorization"))
				require.Len(t, fake.tokens, 1)
				assert.Empty(t, fake.tokens[0].headers.Get("X-Goog-User-Project"))
			})
			t.Run("configured transport", func(t *testing.T) {
				fake := &fakeVertex{}
				m, err := NewVertex(t.Context(), "us-east5", "configured-project", "claude-sonnet-4-5",
					WithHTTPClient(&http.Client{Transport: fake}), WithRequestOptions(option.WithMaxRetries(0)))
				require.NoError(t, err)
				generateHello(t, m)
				require.Len(t, fake.tokens, 1)
				assert.Empty(t, fake.tokens[0].headers.Get("X-Goog-User-Project"))
				require.Len(t, fake.requests, 1)
				assert.Equal(t, tc.env, fake.requests[0].headers.Get("X-Goog-User-Project"))
				assert.Equal(t, "Bearer vertex-token", fake.requests[0].headers.Get("Authorization"))
			})
		})
	}
}

func TestNewVertex_WithHTTPClientCarriesTokenExchange(t *testing.T) {
	const adcEmail = "deployment@key-project.iam.gserviceaccount.com"
	setVertexADCFile(t, serviceAccountKey(t, map[string]string{"client_email": adcEmail}))
	fake := &fakeVertex{}
	m, err := NewVertex(context.Background(), "us-east5", "configured-project", "claude-sonnet-4-5", WithHTTPClient(&http.Client{Transport: fake}), WithRequestOptions(option.WithMaxRetries(0)))
	require.NoError(t, err)
	assert.Empty(t, fake.tokens)
	assert.Empty(t, fake.requests)
	generateHello(t, m)
	require.Len(t, fake.tokens, 1)
	assertVertexTokenRequest(t, fake.tokens[0], adcEmail, fakeTokenURL)
	require.Len(t, fake.requests, 1)
	assert.Equal(t, "Bearer vertex-token", fake.requests[0].headers.Get("Authorization"))
}

func TestNew_WithHTTPClient(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "ambient-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "ambient-token")
	t.Setenv("ANTHROPIC_BASE_URL", "https://ambient.example.test")
	fake := &fakeVertex{}
	m := New("direct-key", "claude-sonnet-4-5", WithHTTPClient(&http.Client{Transport: fake}), WithRequestOptions(option.WithMaxRetries(0)))
	generateHello(t, m)
	require.Len(t, fake.requests, 1)
	assert.Equal(t, "direct-key", fake.requests[0].headers.Get("X-Api-Key"))
	assert.Equal(t, "2023-06-01", fake.requests[0].headers.Get("anthropic-version"))
	assert.Empty(t, fake.requests[0].headers.Get("Authorization"))
	assert.Equal(t, "https://api.anthropic.com/v1/messages", fake.requests[0].url)
}
