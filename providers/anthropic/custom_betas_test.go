package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestModel_CustomAnthropicBeta(t *testing.T) {
	original := vertexGoogleAuth
	t.Cleanup(func() { vertexGoogleAuth = original })
	for _, vertex := range []bool{false, true} {
		for _, streaming := range []bool{false, true} {
			for _, tc := range []struct {
				name    string
				options provider.ProviderOptions
				want    []string
			}{
				{name: "typed", options: provider.BuildProviderOptions(AnthropicOptions{AnthropicBeta: []string{"beta-a", "beta-b", "beta-a", "mcp-client-2025-04-04"}, MCPServers: []MCPServer{{Name: "test", URL: "https://example.com/mcp"}}}), want: []string{"beta-a", "beta-b", "mcp-client-2025-04-04"}},
				{name: "canonical raw", options: makeProviderOpts(`{"anthropicBeta":["beta-a","beta-b","beta-a","mcp-client-2025-04-04"],"mcpServers":[{"type":"url","name":"test","url":"https://example.com/mcp"}]}`), want: []string{"beta-a", "beta-b", "mcp-client-2025-04-04"}},
				{name: "legacy raw ignored", options: makeProviderOpts(`{"betas":["ignored-beta"]}`)},
				{name: "canonical wins", options: makeProviderOpts(`{"anthropicBeta":["beta-a"],"betas":["ignored-beta"]}`), want: []string{"beta-a"}},
				{name: "empty", options: makeProviderOpts(`{"anthropicBeta":[]}`)},
			} {
				t.Run(fmt.Sprintf("vertex=%t/streaming=%t/%s", vertex, streaming, tc.name), func(t *testing.T) {
					var headers http.Header
					client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
						headers = r.Header.Clone()
						return transportResponse(r, streaming), nil
					})}
					m := New("test-key", "claude-sonnet-4-6", WithHTTPClient(client))
					if vertex {
						vertexGoogleAuth = func(ctx context.Context, region, project string, _ ...string) option.RequestOption {
							creds := &google.Credentials{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-token"})}
							return option.Join(option.WithHTTPClient(client), vertexsdk.WithCredentials(ctx, region, project, creds))
						}
						var err error
						m, err = NewVertex(t.Context(), "us-east5", "project", "claude-sonnet-4-6")
						require.NoError(t, err)
					}
					maxTokens := 64
					opts := provider.CallOptions{MaxOutputTokens: &maxTokens, Prompt: []provider.Message{provider.UserText("hello")}, ProviderOptions: tc.options}
					if streaming {
						result, err := m.DoStream(t.Context(), opts)
						require.NoError(t, err)
						for part := range result.Stream {
							require.NotEqual(t, provider.PartError, part.Type)
						}
					} else {
						_, err := m.DoGenerate(t.Context(), opts)
						require.NoError(t, err)
					}
					var got []string
					if value := headers.Get("anthropic-beta"); value != "" {
						got = strings.Split(value, ",")
					}
					assert.ElementsMatch(t, tc.want, got)
				})
			}
		}
	}
}
