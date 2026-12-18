package anthropic

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
)

// NewWithAuthTokenFunc creates a direct Anthropic model that resolves its
// bearer token on each request attempt, including retries. It does not use
// an API key or SDK environment defaults.
// The callback must be non-nil and may run concurrently.
func NewWithAuthTokenFunc(modelID string, resolve func(context.Context) (string, error), opts ...Option) (provider.LanguageModel, error) {
	if resolve == nil {
		return nil, errors.New("anthropic: auth token source is nil")
	}
	m := newDirectModel(modelID, option.WithHeaderDel("X-Api-Key"), opts...)
	m.authTokenFunc = resolve
	return m, nil
}

func (m *model) withAuthToken(opts []option.RequestOption, cancel context.CancelFunc, failure *error) []option.RequestOption {
	if m.authTokenFunc == nil {
		return opts
	}
	return append([]option.RequestOption{option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		ctx := req.Context()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := m.authTokenFunc(ctx)
		if err != nil || strings.TrimSpace(token) == "" {
			message := "anthropic: auth token source returned an empty value"
			if err != nil {
				message = "anthropic: resolving auth token failed"
			}
			*failure = provider.NewAPICallError(provider.APICallErrorOptions{Message: message, Cause: err})
			cancel()
			return nil, *failure
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req.Header.Del("X-Api-Key")
		req.Header.Set("Authorization", "Bearer "+token)
		return next(req)
	})}, opts...)
}
