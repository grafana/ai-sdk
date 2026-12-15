package openai

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
)

// NewResponsesWithAPIKeyFunc creates a native OpenAI Responses model that resolves its
// API key on each request attempt, including retries.
// The callback must be non-nil and may run concurrently.
func NewResponsesWithAPIKeyFunc(modelID string, resolve func(context.Context) (string, error), opts ...Option) (provider.LanguageModel, error) {
	if resolve == nil {
		return nil, errors.New("openai: API key source is nil")
	}
	m := newResponses("", modelID, opts...)
	m.apiKeyFunc = resolve
	return m, nil
}

func (m *model) withAPIKey(opts []option.RequestOption, cancel context.CancelFunc, failure *error) []option.RequestOption {
	if m.apiKeyFunc == nil {
		return opts
	}
	return append(opts, option.WithHeaderDel("Authorization"), option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		ctx := req.Context()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := m.apiKeyFunc(ctx)
		if err != nil || strings.TrimSpace(token) == "" {
			message := "openai: API key source returned an empty value"
			if err != nil {
				message = "openai: resolving API key failed"
			}
			*failure = provider.NewAPICallError(provider.APICallErrorOptions{Message: message, Cause: err})
			cancel()
			return nil, *failure
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return next(req)
	}))
}
