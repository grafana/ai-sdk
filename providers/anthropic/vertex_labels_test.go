package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestVertexLabels(t *testing.T) {
	original := vertexGoogleAuth
	t.Cleanup(func() { vertexGoogleAuth = original })
	creds := &google.Credentials{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "vertex-token"})}

	for _, streaming := range []bool{false, true} {
		var headers http.Header
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			headers = r.Header.Clone()
			return transportResponse(r, streaming), nil
		})}
		vertexGoogleAuth = func(ctx context.Context, region, project string, _ ...string) option.RequestOption {
			return option.Join(option.WithHTTPClient(client), vertexsdk.WithCredentials(ctx, region, project, creds))
		}
		m, err := NewVertex(t.Context(), "us-east5", "project", "claude-sonnet-4-5-20250929", WithRequestOptions(option.WithMaxRetries(0)))
		require.NoError(t, err)

		maxTokens := 64
		send := func(t *testing.T, options provider.ProviderOptions, callHeaders map[string]string) {
			t.Helper()
			call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, MaxOutputTokens: &maxTokens, ProviderOptions: options, Headers: callHeaders}
			if streaming {
				result, err := m.DoStream(t.Context(), call)
				require.NoError(t, err)
				for range result.Stream {
				}
				return
			}
			_, err := m.DoGenerate(t.Context(), call)
			require.NoError(t, err)
		}
		labels := func(value map[string]string) provider.ProviderOptions {
			return provider.BuildProviderOptions(VertexOptions{Labels: value})
		}
		decoded := func(t *testing.T) string {
			t.Helper()
			require.Len(t, headers.Values(vertexLabelsHeader), 1)
			data, err := base64.StdEncoding.DecodeString(headers.Get(vertexLabelsHeader))
			require.NoError(t, err)
			return string(data)
		}

		name := "generate"
		if streaming {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			send(t, labels(map[string]string{"team": "équipe <a&b>"}), nil)
			assert.Equal(t, `{"team":"équipe <a&b>"}`, decoded(t))
			assert.Equal(t, "Bearer vertex-token", headers.Get("Authorization"))

			send(t, labels(map[string]string{}), nil)
			assert.Equal(t, `{}`, decoded(t))

			send(t, labels(map[string]string{"team": "a"}), map[string]string{"X-Vertex-AI-Labels": "explicit"})
			assert.Equal(t, []string{"explicit"}, headers.Values(vertexLabelsHeader))

			send(t, nil, nil)
			assert.Empty(t, headers.Values(vertexLabelsHeader), "labels of an earlier call")

			raw := provider.ProviderOptions{"vertex": provider.RawProviderOption{Key: "vertex", Raw: json.RawMessage(`{"labels":{"team":1}}`)}}
			call := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hi")}, ProviderOptions: raw}
			_, err := m.DoGenerate(t.Context(), call)
			assert.ErrorContains(t, err, "invalid provider options")
			_, err = m.DoStream(t.Context(), call)
			assert.ErrorContains(t, err, "invalid provider options")
		})
	}
}

func TestVertexOptions_JSON(t *testing.T) {
	data, err := json.Marshal(VertexOptions{Labels: map[string]string{}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"labels":{}}`, string(data))

	var decoded VertexOptions
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.NotNil(t, decoded.Labels)

	assert.ErrorContains(t, json.Unmarshal([]byte(`{"labels":{"team":null}}`), &decoded), "must be a string")
}
