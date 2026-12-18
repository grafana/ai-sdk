package byok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
)

var (
	ErrInvalidRequest      = errors.New("gateway byok: invalid request")
	ErrInvalidSelector     = fmt.Errorf("%w: invalid provider/model selector", ErrInvalidRequest)
	ErrBedrockSessionToken = fmt.Errorf("%w: bedrock sessionToken is not supported", ErrInvalidRequest)
)

type Provider string

const (
	Anthropic Provider = "anthropic"
	OpenAI    Provider = "openai"
	Vertex    Provider = "vertex"
	Bedrock   Provider = "bedrock"
)

// Destination is one request selector with its native model and ordered accounts.
type Destination struct {
	Provider  Provider
	Publisher config.VertexPublisher
	Model     string
	Accounts  []account
}

// Selector returns the destination's request selector.
func (d Destination) Selector() string {
	if d.Publisher != "" {
		return string(d.Provider) + "/" + string(d.Publisher) + "/" + d.Model
	}
	return string(d.Provider) + "/" + d.Model
}

// Request is a decoded BYOK request: the requested destination followed by one
// destination per fallback model, in order.
type Request struct {
	Destinations []Destination
}

type account struct {
	nativemodel.Config
	vertex  config.ResolvedVertex
	bedrock bedrockAccount
}

type requestAccount struct {
	nativemodel.Config
	ModelMappings []json.RawMessage `json:"modelMappings"`
}

// DecodeRequest validates the complete request-account map in controls and
// returns the destinations of selector and of each fallback model in
// controls.Models. An invalid selector, requested or fallback, wraps
// [ErrInvalidSelector]; invalid accounts, a destination without accounts, or
// more requested-provider accounts than the attempt bound wrap
// [ErrInvalidRequest]. The selected account count is checked before key
// validation, which stops between accounts if ctx ends. A direct account's
// baseURL is normalized against its provider's native endpoint or listed
// endpoints without DNS. Fallback destinations are bounded by routing
// composition. Destinations of the same provider share a read-only account slice.
func DecodeRequest(ctx context.Context, selector string, controls routing.Controls, endpoints outbound.CustomEndpoints) (Request, error) {
	if err := ctx.Err(); err != nil {
		return Request{}, err
	}
	requested, ok := parseSelector(selector)
	if !ok {
		return Request{}, ErrInvalidSelector
	}
	destinations := []Destination{requested}
	seen := map[string]bool{selector: true}
	for _, fallback := range controls.Models {
		if err := ctx.Err(); err != nil {
			return Request{}, err
		}
		if seen[fallback] {
			continue
		}
		next, ok := parseSelector(fallback)
		if !ok {
			return Request{}, ErrInvalidSelector
		}
		seen[fallback] = true
		destinations = append(destinations, next)
	}
	configs, err := decodeAccounts(ctx, requested.Provider, controls.BYOK, endpoints, nativemodel.ValidateVertexKey)
	if err != nil {
		return Request{}, err
	}
	for i := range destinations {
		accounts := configs[destinations[i].Provider]
		if len(accounts) == 0 {
			return Request{}, fmt.Errorf("%w: gateway.byok requires accounts for each named provider", ErrInvalidRequest)
		}
		destinations[i].Accounts = accounts
	}
	return Request{Destinations: destinations}, nil
}

func parseSelector(selector string) (Destination, bool) {
	name, model, ok := strings.Cut(selector, "/")
	provider := Provider(name)
	if !ok || model == "" || !utf8.ValidString(selector) || !supportedProvider(provider) {
		return Destination{}, false
	}
	if provider != Vertex {
		return Destination{Provider: provider, Model: model}, true
	}
	publisher, model, ok := strings.Cut(model, "/")
	if !ok || model == "" || config.ValidateVertexPublisher(config.VertexPublisher(publisher)) != nil {
		return Destination{}, false
	}
	return Destination{Provider: provider, Publisher: config.VertexPublisher(publisher), Model: model}, true
}

func supportedProvider(name Provider) bool {
	return name == Anthropic || name == OpenAI || name == Vertex || name == Bedrock
}

func decodeAccounts(ctx context.Context, selected Provider, raw json.RawMessage, endpoints outbound.CustomEndpoints, validateVertexKey func(project, location, document string) error) (map[Provider][]account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw = bytes.Trim(raw, " \t\r\n")
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, fmt.Errorf("%w: gateway.byok requires accounts", ErrInvalidRequest)
	}
	invalidFields := fmt.Errorf("%w: gateway.byok has unsupported or invalid fields", ErrInvalidRequest)
	if raw[0] != '{' || !json.Valid(raw) {
		return nil, invalidFields
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, invalidFields
	}
	direct := make(map[Provider][]requestAccount)
	var vertex []vertexRequestAccount
	var hasVertex bool
	var bedrock []bedrockRequestAccount
	var hasBedrock, hasSessionToken bool
	for decoder.More() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key, err := decoder.Token()
		slug, ok := key.(string)
		if err != nil || !ok {
			return nil, invalidFields
		}
		name := Provider(slug)
		switch name {
		case Anthropic, OpenAI:
			var values []requestAccount
			if err := decoder.Decode(&values); err != nil {
				return nil, invalidFields
			}
			direct[name] = values
		case Vertex:
			var values []vertexRequestAccount
			if err := decoder.Decode(&values); err != nil {
				return nil, invalidFields
			}
			vertex, hasVertex = values, true
		case Bedrock:
			var values []bedrockRequestAccount
			if err := decoder.Decode(&values); err != nil {
				return nil, invalidFields
			}
			for _, value := range values {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				hasSessionToken = hasSessionToken || value.SessionToken != nil
			}
			bedrock, hasBedrock = values, true
		default:
			return nil, fmt.Errorf("%w: unsupported gateway.byok provider", ErrInvalidRequest)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if hasSessionToken {
		return nil, ErrBedrockSessionToken
	}
	count := len(direct[selected])
	switch selected {
	case Vertex:
		count = len(vertex)
	case Bedrock:
		count = len(bedrock)
	}
	if count == 0 {
		return nil, fmt.Errorf("%w: gateway.byok requires accounts for each named provider", ErrInvalidRequest)
	}
	if count > config.MaxProviderAttempts {
		return nil, fmt.Errorf("%w: gateway.byok allows at most %d accounts for the selected provider", ErrInvalidRequest, config.MaxProviderAttempts)
	}
	configs := make(map[Provider][]account, len(direct)+2)
	for name, accounts := range direct {
		if err := validateAccounts(ctx, name, accounts, endpoints); err != nil {
			return nil, err
		}
		configs[name] = make([]account, len(accounts))
		for i, value := range accounts {
			configs[name][i] = account{Config: value.Config}
		}
	}
	if hasVertex {
		accounts, err := resolveVertexAccounts(ctx, vertex, validateVertexKey)
		if err != nil {
			return nil, err
		}
		configs[Vertex] = accounts
	}
	if hasBedrock {
		accounts, err := validateBedrockAccounts(ctx, bedrock)
		if err != nil {
			return nil, err
		}
		configs[Bedrock] = accounts
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return configs, nil
}

func validateAccounts(ctx context.Context, name Provider, accounts []requestAccount, endpoints outbound.CustomEndpoints) error {
	if len(accounts) == 0 {
		return fmt.Errorf("%w: gateway.byok requires at least one account per provider", ErrInvalidRequest)
	}
	for i, account := range accounts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(account.ModelMappings) != 0 {
			return fmt.Errorf("%w: modelMappings is not supported", ErrInvalidRequest)
		}
		if account.APIKey == "" {
			return fmt.Errorf("%w: apiKey is required", ErrInvalidRequest)
		}
		if name == Anthropic && (account.Organization != "" || account.Project != "") {
			return fmt.Errorf("%w: organization and project require OpenAI", ErrInvalidRequest)
		}
		if account.BaseURL == "" {
			continue
		}
		endpoint, err := endpoints.Check(account.BaseURL, nativemodel.DefaultBaseURL(string(name)))
		if err != nil {
			return fmt.Errorf("%w: baseURL must be the provider's native endpoint or a listed custom endpoint", ErrInvalidRequest)
		}
		if err := nativemodel.ValidateEndpointScheme(string(name), endpoint); err != nil {
			return fmt.Errorf("%w: baseURL %w", ErrInvalidRequest, err)
		}
		accounts[i].BaseURL = endpoint
	}
	return nil
}
