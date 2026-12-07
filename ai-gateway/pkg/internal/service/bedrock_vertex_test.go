package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	gatewayauth "github.com/grafana/ai-sdk/ai-gateway/pkg/internal/auth"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	providerv4 "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedrockOperatorCatalog_PreflightRejectsTypedServingPolicy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		serve     bool
		blocklist []string
	}{
		{name: "unlisted", serve: true},
		{name: "blocked", blocklist: []string{"amazon.nova-lite-v1:0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := config.File{
				Providers: map[string]config.Provider{"aws": {Type: "bedrock", Region: "us-east-2", ServeAllModels: tc.serve, ModelBlocklist: tc.blocklist}},
				Models:    map[string]config.Model{"assistant": {Name: "Assistant", Primary: config.Primary{Provider: "aws", Model: "amazon.nova-lite-v1:0"}}},
			}
			client := &http.Client{Transport: selectionTransport(func(*http.Request) (*http.Response, error) {
				t.Error("preflight must not make a provider request")
				return nil, fmt.Errorf("unexpected provider request")
			})}
			providers := map[string]config.ResolvedProvider{"aws": {Type: "bedrock", Region: "us-east-2"}}
			result, err := BuildCatalog(t.Context(), file, providers, client, ConfiguredIdentity)
			require.ErrorContains(t, err, "cannot set operator serving policy for Bedrock")
			assert.Nil(t, result)
		})
	}
}

func TestBedrockOperatorCatalog_VertexMixedFallback(t *testing.T) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
		}
	}
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "DUMMYMIXEDACCESS")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "dummy-mixed-secret")
	t.Setenv("AWS_SESSION_TOKEN", "dummy-mixed-session")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "dummy-ambient-bearer")
	file, err := config.ParseModelCatalog(`providers:
  aws: {type: bedrock, region: us-east-2}
  gcp: {type: vertex, project: fixture-project, location: global, auth: service-account, serviceAccountKeyEnv: VERTEX_TEST_KEY}
models:
  mixed:
    name: Mixed
    aliases: [mixed-alias]
    primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}
    fallback: [{provider: gcp, publisher: anthropic, model: claude-sonnet-4-6}]
`)
	require.NoError(t, err)
	key := vertexFixtureKey(t, "fixture@example.test")
	providers, err := file.ResolveProviderSecrets(func(name string) (string, bool) {
		assert.Equal(t, "VERTEX_TEST_KEY", name)
		return key, name == "VERTEX_TEST_KEY"
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		name, vertexFirst, winner, answer string
		order                             []string
	}{
		{"Bedrock to Vertex", "", "vertex", "vertex answer", []string{"bedrock", "oauth", "vertex"}},
		{"Vertex to Bedrock", `,"providerOptions":{"gateway":{"order":["vertex","bedrock"]}}`, "bedrock", "bedrock answer", []string{"oauth", "vertex", "bedrock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			client := &http.Client{Transport: selectionTransport(func(request *http.Request) (*http.Response, error) {
				defer func() { assert.NoError(t, request.Body.Close()) }()
				status := http.StatusOK
				var body string
				var candidate string
				switch request.URL.Host {
				case "oauth2.googleapis.com":
					assert.Equal(t, "/token", request.URL.Path)
					assert.Empty(t, request.Header.Get("X-Amz-Security-Token"))
					calls = append(calls, "oauth")
					body = `{"access_token":"dummy-vertex-access","token_type":"Bearer","expires_in":3600}`
				case "aiplatform.googleapis.com":
					candidate = "vertex"
					assert.Equal(t, "/v1/projects/fixture-project/locations/global/publishers/anthropic/models/claude-sonnet-4-6:rawPredict", request.URL.Path)
					assert.Equal(t, "Bearer dummy-vertex-access", request.Header.Get("Authorization"))
					assert.Empty(t, request.Header.Get("X-Amz-Security-Token"))
					var fields map[string]any
					assert.NoError(t, json.NewDecoder(request.Body).Decode(&fields))
					assert.Equal(t, "vertex-2023-10-16", fields["anthropic_version"])
					assert.Equal(t, float64(48), fields["max_tokens"])
					assert.NotContains(t, fields, "inferenceConfig")
					body = `{"id":"vertex-response","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"vertex answer"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`
				case "bedrock-runtime.us-east-2.amazonaws.com":
					candidate = "bedrock"
					assert.Equal(t, "/model/amazon.nova-lite-v1%3A0/converse", request.URL.EscapedPath())
					assert.Contains(t, request.Header.Get("Authorization"), "Credential=DUMMYMIXEDACCESS/")
					assert.Contains(t, request.Header.Get("Authorization"), "/us-east-2/bedrock/aws4_request")
					assert.Equal(t, "dummy-mixed-session", request.Header.Get("X-Amz-Security-Token"))
					var fields map[string]any
					assert.NoError(t, json.NewDecoder(request.Body).Decode(&fields))
					assert.Equal(t, map[string]any{"maxTokens": float64(48)}, fields["inferenceConfig"])
					assert.NotContains(t, fields, "anthropic_version")
					body = `{"output":{"message":{"role":"assistant","content":[{"text":"bedrock answer"}]}},"stopReason":"end_turn","usage":{"inputTokens":2,"outputTokens":1,"totalTokens":3}}`
				default:
					return nil, fmt.Errorf("unexpected fixture authority %q", request.URL.Host)
				}
				if candidate != "" {
					calls = append(calls, candidate)
					if candidate != tc.winner {
						status, body = http.StatusServiceUnavailable, `{"message":"busy","error":{"type":"overloaded_error","message":"busy"}}`
					}
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
			})}
			models, err := BuildCatalog(t.Context(), file, providers, client, ConfiguredIdentity)
			require.NoError(t, err)
			rows, err := models.ListModels(t.Context())
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Len(t, rows[0].Candidates, 2)
			assert.Empty(t, rows[0].Candidates[0].Publisher)
			assert.Equal(t, config.VertexPublisherAnthropic, rows[0].Candidates[1].Publisher)
			assert.Empty(t, calls)
			runtime, err := execution.New(execution.Config{Selector: NewSelector(models, nil, nil), Limits: execution.DefaultLimits})
			require.NoError(t, err)
			wire, err := providerv4.New(runtime)
			require.NoError(t, err)
			input := `{"prompt":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"maxOutputTokens":48` + tc.vertexFirst + `}`
			res := serveVertexAdapter(callerContext(t, gatewayauth.ConfiguredAccounts), wire, "/language-model", input, "mixed-alias", false)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			assert.Contains(t, res.Body.String(), tc.answer)
			assert.Equal(t, tc.order, calls)
			var result struct {
				ProviderMetadata struct {
					Gateway struct{ Execution execution.Overview }
				}
			}
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
			view := result.ProviderMetadata.Gateway.Execution
			assert.Equal(t, "mixed-alias", view.RequestedModelID)
			assert.Equal(t, "mixed", view.CanonicalModelID)
			require.Len(t, view.Attempts, 2)
			assert.Equal(t, tc.winner, view.Attempts[1].Provider)
			assert.EqualValues(t, "failed", view.Attempts[0].Outcome)
			assert.EqualValues(t, "selected", view.Attempts[1].Outcome)
			for _, attempt := range view.Attempts {
				if attempt.Provider == "vertex" {
					assert.Equal(t, config.VertexPublisherAnthropic, attempt.Publisher)
				} else {
					assert.Empty(t, attempt.Publisher)
				}
			}
		})
	}
}
