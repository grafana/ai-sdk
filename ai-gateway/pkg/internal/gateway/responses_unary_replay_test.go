package gateway

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/test/platformhost"
)

func TestResponses_OfficialGoUnaryUpstreamReplay(t *testing.T) {
	fixture, err := os.ReadFile("../../../../test/conformance/openai/upstream/unary-phase/input.response.json")
	require.NoError(t, err)
	const model = "gpt-5.3-codex"
	const directKey = "direct-fixture-key"
	type request struct {
		Model  string          `json:"model"`
		Input  json.RawMessage `json:"input"`
		Store  *bool           `json:"store"`
		Stream bool            `json:"stream"`
	}
	type observation struct {
		method, path, auth string
		body               request
		err                error
	}
	seen := make(chan observation, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/responses", func(w http.ResponseWriter, r *http.Request) {
		got := observation{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")}
		got.err = json.NewDecoder(r.Body).Decode(&got.body)
		select {
		case seen <- got:
		default:
			t.Error("unexpected native request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	})
	server := httptest.NewUnstartedServer(mux)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{endpointCertificate}}
	server.StartTLS()
	t.Cleanup(server.Close)
	h := newHarnessWithOptions(t, platformhost.TopologySelfHosted, harnessOptions{env: map[string]string{
		"GF_PLUGIN_MODEL_CATALOG": fmt.Sprintf(`providers:
  responses: {type: openai, apiKeyEnv: OPENAI_SECRET, baseURL: %q}
models:
  public:
    name: Public
    primary: {provider: responses, model: %s}
`, server.URL+"/v1", model),
		"OPENAI_SECRET": endpointCatalogKey,
	}})
	token := h.host.AddServiceAccount("unary-replay", testNamespace)
	mux.Handle("/", h.server.Config.Handler)

	invoke := func(base, key, selector string) *responses.Response {
		t.Helper()
		client := openai.NewClient(option.WithBaseURL(base), option.WithAPIKey(key), option.WithMaxRetries(0))
		got, err := client.Responses.New(t.Context(), responses.ResponseNewParams{
			Model: selector,
			Input: responses.ResponseNewParamsInputUnion{OfString: openai.String("Hello")},
			Store: openai.Bool(false),
		})
		require.NoError(t, err)
		return got
	}
	direct := invoke(server.URL+"/v1/", directKey, model)
	mounted := invoke(server.URL+strings.TrimPrefix(h.url("v1/"), h.server.URL), token, "public")

	require.Len(t, seen, 2)
	for _, tc := range []struct{ key, input string }{
		{directKey, `"Hello"`},
		{endpointCatalogKey, `[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}]`},
	} {
		got := <-seen
		require.NoError(t, got.err)
		assert.Equal(t, http.MethodPost, got.method)
		assert.Equal(t, "/v1/responses", got.path)
		assert.Equal(t, "Bearer "+tc.key, got.auth)
		assert.Equal(t, model, got.body.Model)
		require.NotNil(t, got.body.Store)
		assert.False(t, *got.body.Store)
		assert.False(t, got.body.Stream)
		assert.JSONEq(t, tc.input, string(got.body.Input))
	}

	assert.Equal(t, "response", string(mounted.Object))
	assert.Equal(t, "completed", string(mounted.Status))
	assert.Equal(t, string(direct.Status), string(mounted.Status))
	require.Len(t, direct.Output, 2)
	require.Len(t, mounted.Output, len(direct.Output))
	for i, want := range direct.Output {
		got := mounted.Output[i]
		require.Equal(t, "message", want.Type)
		require.Equal(t, want.Type, got.Type)
		assert.Equal(t, want.Role, got.Role)
		assert.Equal(t, want.Status, got.Status)
		require.Len(t, want.Content, 1)
		require.Len(t, got.Content, 1)
		assert.Equal(t, "output_text", got.Content[0].Type)
		assert.Equal(t, want.Content[0].Text, got.Content[0].Text)
		assert.Empty(t, got.Content[0].Annotations)
	}
	assert.Positive(t, direct.Usage.TotalTokens)
	assert.Equal(t, direct.Usage.InputTokens, mounted.Usage.InputTokens)
	assert.Equal(t, direct.Usage.InputTokensDetails.CachedTokens, mounted.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, direct.Usage.OutputTokens, mounted.Usage.OutputTokens)
	assert.Equal(t, direct.Usage.OutputTokensDetails.ReasoningTokens, mounted.Usage.OutputTokensDetails.ReasoningTokens)
	assert.Equal(t, direct.Usage.TotalTokens, mounted.Usage.TotalTokens)
}
