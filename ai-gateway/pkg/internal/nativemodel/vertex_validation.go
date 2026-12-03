package nativemodel

import (
	"context"
	"fmt"
	"net/http"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
)

// NewVertex constructs a model bound to one operator account.
func NewVertex(ctx context.Context, account config.ResolvedVertex, publisher config.VertexPublisher, modelID string, client *http.Client) (provider.LanguageModel, error) {
	if err := config.ValidateVertexPublisher(publisher); err != nil {
		return nil, err
	}
	options := []anthropic.Option{anthropic.WithHTTPClient(client), anthropic.WithRequestOptions(option.WithMaxRetries(0))}
	switch account.Auth {
	case config.VertexServiceAccount:
		return anthropic.NewVertexWithCredentials(ctx, account.Location, account.Project, modelID, []byte(account.ServiceAccountKey), options...)
	case config.VertexDeploymentIdentity:
		return anthropic.NewVertex(ctx, account.Location, account.Project, modelID, options...)
	default:
		return nil, fmt.Errorf("gateway vertex: unsupported credential source")
	}
}

// ValidateVertexKey uses the SDK's local key validation without invoking a model.
func ValidateVertexKey(project, location, serviceAccountKey string) error {
	const validationModelID = "validation-only"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := anthropic.NewVertexWithCredentials(ctx, location, project, validationModelID, []byte(serviceAccountKey))
	return err
}
