package service

import (
	"context"
	"errors"
	"net"
	"net/url"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

type vertexModel struct {
	provider.LanguageModel
}

func (m vertexModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	result, err := m.LanguageModel.DoGenerate(ctx, options)
	return result, vertexSetupError(ctx, err)
}

func (m vertexModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	result, err := m.LanguageModel.DoStream(ctx, options)
	return result, vertexSetupError(ctx, err)
}

func vertexSetupError(ctx context.Context, err error) error {
	if !errors.Is(err, anthropic.ErrVertexTokenSource) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	retryable := true
	status := 0
	if api, ok := errors.AsType[*provider.APICallError](err); ok && api != nil {
		retryable = api.IsRetryable
		if api.StatusCode >= 100 && api.StatusCode <= 599 {
			status = api.StatusCode
		}
	} else if vertexTokenTimeout(err) {
		return context.DeadlineExceeded
	}
	return provider.NewAPICallError(provider.APICallErrorOptions{
		Message:     "upstream token exchange failed",
		StatusCode:  status,
		IsRetryable: &retryable,
	})
}

func vertexTokenTimeout(err error) bool {
	if request, ok := errors.AsType[*url.Error](err); ok && request != nil {
		err = request.Err
	}
	cause, ok := errors.AsType[net.Error](err)
	return ok && cause.Timeout()
}
