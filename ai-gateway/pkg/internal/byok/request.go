package byok

import (
	"bytes"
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
	Bedrock   Provider = "bedrock"
)

// Destination is one native provider/model of a request and its ordered
// accounts.
type Destination struct {
	Provider Provider
	Model    string
	Accounts []account
}

// Selector returns the destination's provider/model selector.
func (d Destination) Selector() string { return string(d.Provider) + "/" + d.Model }

// Request is a decoded BYOK request: the requested destination followed by one
// destination per fallback model, in order.
type Request struct {
	Destinations []Destination
}

type account struct {
	nativemodel.Config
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
// [ErrInvalidRequest]. An account's baseURL equal to its provider's native
// endpoint is cleared, and any other must match one of endpoints, without a
// DNS lookup, and is stored normalized; error messages never contain it.
// Fallback
// destinations are bounded by routing composition instead. A repeated selector
// is decoded once, and destinations of the same provider share one read-only
// account slice.
func DecodeRequest(selector string, controls routing.Controls, endpoints outbound.CustomEndpoints) (Request, error) {
	selected, model, ok := parseSelector(selector)
	if !ok {
		return Request{}, ErrInvalidSelector
	}
	configs, err := decodeAccounts(controls.BYOK, endpoints)
	if err != nil {
		return Request{}, err
	}
	requested, err := destination(selected, model, configs)
	if err != nil {
		return Request{}, err
	}
	if len(requested.Accounts) > config.MaxProviderAttempts {
		return Request{}, fmt.Errorf("%w: gateway.byok allows at most %d accounts for the selected provider", ErrInvalidRequest, config.MaxProviderAttempts)
	}
	request := Request{Destinations: []Destination{requested}}
	seen := map[string]bool{selector: true}
	for _, fallback := range controls.Models {
		name, model, ok := parseSelector(fallback)
		if !ok {
			return Request{}, ErrInvalidSelector
		}
		if seen[fallback] {
			continue
		}
		seen[fallback] = true
		next, err := destination(name, model, configs)
		if err != nil {
			return Request{}, err
		}
		request.Destinations = append(request.Destinations, next)
	}
	return request, nil
}

func parseSelector(selector string) (Provider, string, bool) {
	name, model, ok := strings.Cut(selector, "/")
	provider := Provider(name)
	return provider, model, ok && model != "" && utf8.ValidString(selector) && supportedProvider(provider)
}

func supportedProvider(name Provider) bool {
	return name == Anthropic || name == OpenAI || name == Bedrock
}

func decodeAccounts(raw json.RawMessage, endpoints outbound.CustomEndpoints) (map[Provider][]account, error) {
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
	var bedrockAccounts []bedrockRequestAccount
	hasBedrock := false
	for decoder.More() {
		key, err := decoder.Token()
		selector, ok := key.(string)
		if err != nil || !ok {
			return nil, invalidFields
		}
		name := Provider(selector)
		switch name {
		case Bedrock:
			var values []bedrockRequestAccount
			if err := decoder.Decode(&values); err != nil {
				return nil, invalidFields
			}
			for _, value := range values {
				if value.SessionToken != nil {
					return nil, ErrBedrockSessionToken
				}
			}
			bedrockAccounts, hasBedrock = values, true
		case Anthropic, OpenAI:
			var values []requestAccount
			if err := decoder.Decode(&values); err != nil {
				return nil, invalidFields
			}
			direct[name] = values
		default:
			return nil, fmt.Errorf("%w: unsupported gateway.byok provider", ErrInvalidRequest)
		}
	}
	configs := make(map[Provider][]account, len(direct)+1)
	for name, accounts := range direct {
		if err := validateAccounts(name, accounts, endpoints); err != nil {
			return nil, err
		}
		configs[name] = make([]account, len(accounts))
		for i, value := range accounts {
			configs[name][i] = account{Config: value.Config}
		}
	}
	if hasBedrock {
		validated, err := validateBedrockAccounts(bedrockAccounts)
		if err != nil {
			return nil, err
		}
		configs[Bedrock] = validated
	}
	return configs, nil
}

func validateAccounts(name Provider, accounts []requestAccount, endpoints outbound.CustomEndpoints) error {
	if len(accounts) == 0 {
		return fmt.Errorf("%w: gateway.byok requires at least one account per provider", ErrInvalidRequest)
	}
	for i, account := range accounts {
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
		accounts[i].BaseURL = endpoint
	}
	return nil
}

func destination(name Provider, model string, configs map[Provider][]account) (Destination, error) {
	accounts := configs[name]
	if len(accounts) == 0 {
		return Destination{}, fmt.Errorf("%w: gateway.byok requires accounts for each named provider", ErrInvalidRequest)
	}
	return Destination{Provider: name, Model: model, Accounts: accounts}, nil
}
