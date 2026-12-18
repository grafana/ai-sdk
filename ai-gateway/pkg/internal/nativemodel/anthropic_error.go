package nativemodel

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/provider"
)

type anthropicModel struct {
	provider.LanguageModel
}

func (m anthropicModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	ctx, readError := outbound.TrackErrorResponseRead(ctx)
	result, err := m.LanguageModel.DoGenerate(ctx, options)
	return result, restoreAnthropicResponseReadError(err, readError())
}

func (m anthropicModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	ctx, readError := outbound.TrackErrorResponseRead(ctx)
	result, err := m.LanguageModel.DoStream(ctx, options)
	return result, restoreAnthropicResponseReadError(err, readError())
}

func restoreAnthropicResponseReadError(err, readError error) error {
	if readError != nil {
		if apiErr, ok := errors.AsType[*provider.APICallError](err); ok && apiErr.StatusCode >= http.StatusBadRequest {
			return fmt.Errorf("error reading response body: %w", readError)
		}
	}
	return err
}
