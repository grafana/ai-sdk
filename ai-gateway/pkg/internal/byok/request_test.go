package byok

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodeGateway decodes raw call-level gateway controls as a BYOK caller sends
// them.
func decodeGateway(selector string, raw json.RawMessage) (Request, error) {
	return decodeListed(selector, raw, outbound.CustomEndpoints{})
}

// decodeListed decodes raw call-level gateway controls as a BYOK caller sends
// them, with endpoints listed.
func decodeListed(selector string, raw json.RawMessage, endpoints outbound.CustomEndpoints) (Request, error) {
	controls, err := routing.Decode(raw, routing.RequestAccountAccess)
	if err != nil {
		return Request{}, err
	}
	return DecodeRequest(selector, controls, endpoints)
}

// atEndpoint returns request with every account's baseURL set to endpoint, as
// decoding stores a listed custom endpoint.
func atEndpoint(request Request, endpoint string) Request {
	for _, destination := range request.Destinations {
		for i := range destination.Accounts {
			destination.Accounts[i].BaseURL = endpoint
		}
	}
	return request
}

// newAll returns the model that tries every account of request in order.
func newAll(request Request, client *http.Client) (provider.LanguageModel, error) {
	var placements []routing.Placement
	for g, destination := range request.Destinations {
		for c := range destination.Accounts {
			placements = append(placements, routing.Placement{Group: g, Candidate: c})
		}
	}
	return New(request, placements, client)
}

func TestDecodeRequest_FallbackModels(t *testing.T) {
	const accounts = `"byok":{"anthropic":[{"apiKey":"a1"},{"apiKey":"a2"}],"openai":[{"apiKey":"o1"}]}`
	got, err := decodeGateway("anthropic/x", json.RawMessage(`{`+accounts+`,"models":["openai/y","anthropic/z/w"]}`))
	require.NoError(t, err)
	require.Len(t, got.Destinations, 3)
	for i, want := range []struct {
		provider Provider
		model    string
		keys     []string
	}{
		{Anthropic, "x", []string{"a1", "a2"}},
		{OpenAI, "y", []string{"o1"}},
		{Anthropic, "z/w", []string{"a1", "a2"}},
	} {
		destination := got.Destinations[i]
		assert.Equal(t, want.provider, destination.Provider)
		assert.Equal(t, want.model, destination.Model)
		keys := make([]string, len(destination.Accounts))
		for j, account := range destination.Accounts {
			keys[j] = account.APIKey
		}
		assert.Equal(t, want.keys, keys)
	}
}

func TestDecodeRequest_RoutingRefusals(t *testing.T) {
	const accounts = `"byok":{"anthropic":[{"apiKey":"dummy-secret"}]}`
	for _, tc := range []struct {
		name, raw string
		want      error
	}{
		{name: "fallback provider without accounts", raw: `{` + accounts + `,"models":["openai/y"]}`, want: ErrInvalidRequest},
		{name: "fallback without split", raw: `{` + accounts + `,"models":["configured-alias"]}`, want: ErrInvalidSelector},
		{name: "fallback with unsupported provider", raw: `{` + accounts + `,"models":["unsupported/y"]}`, want: ErrInvalidSelector},
		{name: "bedrock fallback without accounts", raw: `{` + accounts + `,"models":["bedrock/y"]}`, want: ErrInvalidRequest},
		{name: "fallback with empty model", raw: `{` + accounts + `,"models":["anthropic/"]}`, want: ErrInvalidSelector},
		{name: "requested credentials precede fallback", raw: `{"byok":{"openai":[{"apiKey":"o"}]},"models":["bedrock/y"]}`, want: ErrInvalidRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeGateway("anthropic/x", json.RawMessage(tc.raw))
			require.ErrorIs(t, err, tc.want)
			if tc.want == ErrInvalidRequest {
				assert.NotErrorIs(t, err, ErrInvalidSelector)
			}
			assert.Zero(t, got)
			assert.NotContains(t, err.Error(), "dummy-secret")
		})
	}
}

func TestDecodeRequest_DoesNotEnableBedrockWorkload(t *testing.T) {
	const accounts = `{"byok":{"bedrock":[{"apiKey":"dummy-secret","region":"us-east-2"}]}}`
	result, err := decodeGateway("bedrock/amazon.nova-lite-v1:0", json.RawMessage(accounts))
	require.ErrorIs(t, err, ErrInvalidRequest)
	assert.Zero(t, result)
	assert.NotContains(t, err.Error(), "dummy-secret")
}

func TestDecodeRequest_LargeFallbackAccounts(t *testing.T) {
	const fallbackAccounts = 1000
	openai := make([]map[string]string, fallbackAccounts)
	for i := range openai {
		openai[i] = map[string]string{"apiKey": "dummy-o"}
	}
	models := make([]string, 0, 2*fallbackAccounts)
	for range fallbackAccounts {
		models = append(models, "openai/backup", "anthropic/x")
	}
	models = append(models, "openai/other")
	raw, err := json.Marshal(map[string]any{
		"byok":   map[string]any{"anthropic": []map[string]string{{"apiKey": "dummy-a1"}}, "openai": openai},
		"models": models,
		"only":   []string{"anthropic"},
	})
	require.NoError(t, err)
	got, err := decodeGateway("anthropic/x", raw)
	require.NoError(t, err)
	selectors := make([]string, len(got.Destinations))
	for i, destination := range got.Destinations {
		selectors[i] = destination.Selector()
	}
	assert.Equal(t, []string{"anthropic/x", "openai/backup", "openai/other"}, selectors)
	require.Len(t, got.Destinations[1].Accounts, fallbackAccounts)
	assert.Same(t, &got.Destinations[1].Accounts[0], &got.Destinations[2].Accounts[0])
	groups := got.Groups()
	require.Len(t, groups, 3)
	for _, group := range groups[1:] {
		assert.Len(t, group.Candidates, config.MaxProviderAttempts+1)
	}
	placements, err := routing.Compose(groups, &[]string{"anthropic"}, nil, config.MaxProviderAttempts)
	require.NoError(t, err)
	assert.Equal(t, []routing.Placement{{Group: 0, Candidate: 0}}, placements)
	_, err = routing.Compose(groups, &[]string{"openai"}, nil, config.MaxProviderAttempts)
	require.ErrorIs(t, err, execution.ErrRoutingAttemptBound)
}
