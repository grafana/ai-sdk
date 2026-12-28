package registry

import (
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
)

// WrapProvider returns a Provider whose language models are wrapped with the
// given middleware, in the order [middleware.WrapLanguageModel] applies it.
// Errors from p are returned unchanged.
//
// When the result is registered in a [ProviderRegistry] that also has
// [WithLanguageModelMiddleware], the provider middleware runs inside the
// registry middleware.
func WrapProvider(p Provider, mws ...middleware.Middleware) Provider {
	return wrappedProvider{provider: p, middlewares: mws}
}

type wrappedProvider struct {
	provider    Provider
	middlewares []middleware.Middleware
}

func (w wrappedProvider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	model, err := w.provider.LanguageModel(modelID)
	if err != nil || model == nil {
		return model, err
	}
	return middleware.WrapLanguageModel(model, w.middlewares...), nil
}
