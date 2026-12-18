package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestModel_VertexModelIDOnWire(t *testing.T) {
	const project = "test project"
	const vertexPath = "/v1/projects/test%20project/locations/us-east5/publishers/anthropic/models/"
	const vertexHost = "https://us-east5-aiplatform.googleapis.com"
	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "")
	original := vertexFindDefaultCredentials
	t.Cleanup(func() { vertexFindDefaultCredentials = original })
	vertexFindDefaultCredentials = func(context.Context, ...string) (*google.Credentials, error) {
		return &google.Credentials{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-token"})}, nil
	}
	key := serviceAccountKey(t, nil)

	for _, tc := range []struct {
		modelID string
		wireID  string
	}{
		{"claude-future-model", "claude-future-model"},
		{"claude-sonnet-4-5", "claude-sonnet-4-5@20250929"},
		{"claude-sonnet-4-5@20250929", "claude-sonnet-4-5@20250929"},
		{"claude-future-model@latest", "claude-future-model@latest"},
	} {
		for _, auth := range []string{"adc", "key", "direct"} {
			for _, action := range []string{"rawPredict", "streamRawPredict"} {
				t.Run(tc.modelID+"/"+auth+"/"+action, func(t *testing.T) {
					streaming := action == "streamRawPredict"
					requests := 0
					client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
						if r.URL.String() == fakeTokenURL {
							return jsonResponse(r, `{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`), nil
						}
						requests++
						assert.Equal(t, http.MethodPost, r.Method)
						var body map[string]json.RawMessage
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							return nil, err
						}
						if auth == "direct" {
							assert.Equal(t, "https://api.anthropic.com/v1/messages", r.URL.String())
							assert.Equal(t, "test-key", r.Header.Get("X-Api-Key"))
							assert.Equal(t, anthropicAPIVersion, r.Header.Get("Anthropic-Version"))
							assert.JSONEq(t, `"`+tc.modelID+`"`, string(body["model"]))
							assert.NotContains(t, body, "anthropic_version")
						} else {
							path := vertexPath + tc.wireID + ":" + action
							assert.Equal(t, vertexHost+path, r.URL.String())
							assert.Equal(t, path, r.URL.RequestURI())
							assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
							assert.Empty(t, r.Header.Get("X-Api-Key"))
							assert.Empty(t, r.Header.Get("Anthropic-Version"))
							assert.NotContains(t, body, "model")
							assert.Equal(t, `"vertex-2023-10-16"`, string(body["anthropic_version"]))
						}
						if streaming {
							assert.Equal(t, "true", string(body["stream"]))
						} else {
							assert.NotContains(t, body, "stream")
						}
						return transportResponse(r, streaming), nil
					})}
					opts := []Option{WithHTTPClient(client), WithRequestOptions(option.WithMaxRetries(0))}
					var m provider.LanguageModel
					var err error
					switch auth {
					case "adc":
						m, err = NewVertex(t.Context(), "us-east5", project, tc.modelID, opts...)
					case "key":
						m, err = NewVertexWithCredentials(t.Context(), "us-east5", project, tc.modelID, key, opts...)
					case "direct":
						m = New("test-key", tc.modelID, opts...)
					}
					require.NoError(t, err)
					assert.Equal(t, tc.modelID, m.ModelID())
					if streaming {
						result, err := m.DoStream(t.Context(), helloCall())
						require.NoError(t, err)
						var finished bool
						for part := range result.Stream {
							assert.NotEqual(t, provider.PartError, part.Type)
							finished = finished || part.Type == provider.PartFinish
						}
						assert.True(t, finished)
					} else {
						result := generateHello(t, m)
						require.Len(t, result.Content, 1)
						assert.Equal(t, "hello", result.Content[0].Text)
					}
					assert.Equal(t, 1, requests)
				})
			}
		}
	}
}
