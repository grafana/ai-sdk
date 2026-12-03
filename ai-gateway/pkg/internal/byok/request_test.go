package byok

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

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
	return DecodeRequest(context.Background(), selector, controls, endpoints)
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

func TestDecodeAccounts_AdmitsSelectedCountBeforeKeyValidation(t *testing.T) {
	const vertex = `{"project":"fixture-project","location":"global","googleCredentials":{"clientEmail":"fixture@example.test","privateKey":"dummy"}}`
	const direct = `{"apiKey":"dummy"}`
	tooMany := func(entry string) string {
		return "[" + strings.Repeat(entry+",", config.MaxProviderAttempts) + entry + "]"
	}
	for _, tc := range []struct {
		name, fields string
		selected     Provider
		wantCalls    int
		tooMany      bool
	}{
		{"last duplicate is over limit", `"vertex":[` + vertex + `],"vertex":` + tooMany(vertex), Vertex, 0, true},
		{"selected direct over limit does not validate unused Vertex", `"openai":` + tooMany(direct) + `,"vertex":[` + vertex + `]`, OpenAI, 0, true},
		{"over-limit earlier duplicate is replaced", `"vertex":` + tooMany(vertex) + `,"vertex":[` + vertex + `]`, Vertex, 1, false},
		{"admitted direct selection validates unused Vertex", `"anthropic":[` + direct + `],"vertex":` + tooMany(vertex), Anthropic, config.MaxProviderAttempts + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			got, err := decodeAccounts(t.Context(), tc.selected, json.RawMessage(`{`+tc.fields+`}`), outbound.CustomEndpoints{}, func(_, _, _ string) error {
				calls++
				return nil
			})
			if tc.tooMany {
				assert.ErrorIs(t, err, ErrInvalidRequest)
				assert.ErrorContains(t, err, "at most")
				assert.Nil(t, got)
			} else {
				require.NoError(t, err)
				assert.NotEmpty(t, got[tc.selected])
			}
			assert.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestDecodeAccounts_StopsKeyValidationOnContextEnd(t *testing.T) {
	const vertex = `{"project":"fixture-project","location":"global","googleCredentials":{"clientEmail":"fixture@example.test","privateKey":"dummy"}}`
	raw := json.RawMessage(`{"anthropic":[{"apiKey":"dummy"}],"vertex":[` + vertex + `,` + vertex + `,` + vertex + `]}`)
	for _, tc := range []struct {
		name            string
		expired, badKey bool
		want            error
		wantCalls       int
		category        execution.Category
	}{
		{name: "in-progress cancellation stops before next key", want: context.Canceled, wantCalls: 1, category: execution.CategoryCancellation},
		{name: "in-progress cancellation beats invalid key", badKey: true, want: context.Canceled, wantCalls: 1, category: execution.CategoryCancellation},
		{name: "expired before validation", expired: true, want: context.DeadlineExceeded, category: execution.CategoryTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.expired {
				deadlineCtx, cancelDeadline := context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancelDeadline()
				ctx = deadlineCtx
			}
			var calls int
			got, err := decodeAccounts(ctx, Anthropic, raw, outbound.CustomEndpoints{}, func(_, _, _ string) error {
				calls++
				cancel()
				if tc.badKey {
					return errors.New("dummy invalid key")
				}
				return nil
			})
			require.ErrorIs(t, err, tc.want)
			assert.NotErrorIs(t, err, ErrInvalidRequest)
			assert.Nil(t, got)
			assert.Equal(t, tc.wantCalls, calls)
			category, _ := execution.ClassifySelection(err)
			assert.Equal(t, tc.category, category)
		})
	}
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
		{name: "fallback selector precedes credentials", raw: `{"byok":{"openai":[{"apiKey":"o"}]},"models":["vertex/google/y"]}`, want: ErrInvalidSelector},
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

func TestDecodeRequest_VertexAndDirectDestinations(t *testing.T) {
	const direct = "anthropic/anthropic/direct/model"
	const firstVertex = "vertex/anthropic/first/model"
	const secondVertex = "vertex/anthropic/second/model"
	raw, err := json.Marshal(map[string]any{
		"byok": map[string]any{
			"anthropic": []map[string]string{{"apiKey": "direct"}},
			"vertex":    []vertexRequestAccount{vertexTestAccount(t), vertexTestAccount(t)},
		},
		"models": []string{firstVertex, secondVertex, firstVertex},
	})
	require.NoError(t, err)
	request, err := decodeGateway(direct, raw)
	require.NoError(t, err)
	require.Len(t, request.Destinations, 3)
	assert.Equal(t, direct, request.Destinations[0].Selector())
	assert.Equal(t, "anthropic/direct/model", request.Destinations[0].Model)
	assert.Equal(t, firstVertex, request.Destinations[1].Selector())
	assert.Equal(t, secondVertex, request.Destinations[2].Selector())
	assert.Equal(t, "first/model", request.Destinations[1].Model)
	assert.Equal(t, "second/model", request.Destinations[2].Model)
	assert.Same(t, &request.Destinations[1].Accounts[0], &request.Destinations[2].Accounts[0])
	only := []string{"vertex"}
	placements, err := routing.Compose(request.Groups(), &only, []string{"anthropic", "vertex"}, config.MaxProviderAttempts)
	require.NoError(t, err)
	assert.Equal(t, []routing.Placement{{Group: 1, Candidate: 0}, {Group: 1, Candidate: 1}, {Group: 2, Candidate: 0}, {Group: 2, Candidate: 1}}, placements)
}

func TestDecodeRequest_VertexPublisherBeforeCredentials(t *testing.T) {
	const badKey = `"byok":{"anthropic":[{"apiKey":"direct"}],"vertex":[{"project":"fixture","location":"global","googleCredentials":{"clientEmail":"dummy@example.test","privateKey":"invalid-key"}}]}`
	for _, invalid := range []string{"vertex", "vertex/claude-sonnet-4-6", "vertex/anthropic", "vertex/anthropic/", "vertex//model", "vertex/Anthropic/model", "vertex/google/model"} {
		t.Run(invalid, func(t *testing.T) {
			_, err := decodeGateway(invalid, json.RawMessage(`{`+badKey+`}`))
			require.ErrorIs(t, err, ErrInvalidSelector)
			fallback, err := json.Marshal([]string{invalid})
			require.NoError(t, err)
			_, err = decodeGateway("anthropic/direct/model", json.RawMessage(`{`+badKey+`,"models":`+string(fallback)+`}`))
			require.ErrorIs(t, err, ErrInvalidSelector)
		})
	}
	_, err := decodeGateway("vertex/anthropic/model", json.RawMessage(`{`+badKey+`}`))
	require.ErrorIs(t, err, ErrInvalidRequest)
	require.NotErrorIs(t, err, ErrInvalidSelector)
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
