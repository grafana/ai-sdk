package nativeoptions

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
)

// CheckResponsesStorage checks explicit OpenAI storage opt-in before routing an
// operator-account request. The native provider still validates option types.
func CheckResponsesStorage(options provider.ProviderOptions) error {
	var store *bool
	switch settings := options["openai"].(type) {
	case provider.RawProviderOption:
		var selection struct {
			Store *bool `json:"store"`
		}
		if err := json.Unmarshal(settings.Raw, &selection); err == nil {
			store = selection.Store
		}
	case openai.OpenAIResponsesOptions:
		store = settings.Store
	}
	if store != nil && *store {
		return execution.ErrResponseStorage
	}
	return nil
}

// StatelessResponses enforces store=false for operator Responses candidates.
func StatelessResponses(model provider.LanguageModel) provider.LanguageModel {
	azureFallback := model.Provider() == "openai"
	transform := middleware.Middleware{
		TransformParams: func(_ context.Context, input middleware.TransformParamsInput) (provider.CallOptions, error) {
			return statelessResponsesOptions(input.Params, azureFallback)
		},
	}
	return middleware.Wrap(middleware.WrapOptions{Model: model, Middleware: []middleware.Middleware{transform}})
}

func statelessResponsesOptions(options provider.CallOptions, azureFallback bool) (provider.CallOptions, error) {
	key := "openai"
	settings, found, err := provider.ResolveOption[openai.OpenAIResponsesOptions](options.ProviderOptions, key)
	if err == nil && !found && azureFallback {
		settings, found, err = provider.ResolveOption[openai.OpenAIResponsesOptions](options.ProviderOptions, "azure")
		if found {
			key = "azure"
		}
	}
	if err != nil {
		return provider.CallOptions{}, err
	}
	if settings.Store != nil {
		if *settings.Store {
			return provider.CallOptions{}, execution.ErrResponseStorage
		}
		return options, nil
	}
	store := false
	settings.Store = &store
	if options.ProviderOptions == nil {
		options.ProviderOptions = make(provider.ProviderOptions, 1)
	} else {
		options.ProviderOptions = maps.Clone(options.ProviderOptions)
	}
	options.ProviderOptions[key] = settings
	return options, nil
}
