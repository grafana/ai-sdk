package nativemodel

import (
	"context"
	"errors"
	"net/http"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/provider"
)

type anthropicModel struct {
	provider.LanguageModel
}

func (m anthropicModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	ctx, exceeded := outbound.TrackErrorResponseLimit(ctx)
	result, err := m.LanguageModel.DoGenerate(ctx, options)
	return result, restoreAnthropicResponseLimit(err, exceeded())
}

func (m anthropicModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	ctx, exceeded := outbound.TrackErrorResponseLimit(ctx)
	result, err := m.LanguageModel.DoStream(ctx, options)
	return result, restoreAnthropicResponseLimit(err, exceeded())
}

func restoreAnthropicResponseLimit(err error, exceeded bool) error {
	if exceeded {
		if apiErr, ok := errors.AsType[*provider.APICallError](err); ok && apiErr.StatusCode >= http.StatusBadRequest {
			return outbound.ErrResponseTooLarge
		}
	}
	return err
}
