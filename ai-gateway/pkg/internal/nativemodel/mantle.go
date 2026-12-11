package nativemodel

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/bedrock/mantle"
	openaibedrock "github.com/openai/openai-go/v3/bedrock"
	"github.com/openai/openai-go/v3/option"
)

// NewBedrockMantle constructs a Responses candidate and defers the SDK's credential check until invocation.
func NewBedrockMantle(region, modelID string, client *http.Client, credentials aws.CredentialsProvider) provider.LanguageModel {
	baseURL := mantle.RegionalBaseURL(region, modelID)
	return bedrockModel{
		mantleURL: baseURL + "/responses",
		LanguageModel: &mantleModel{
			modelID: modelID,
			client:  client,
			config: mantle.Config{
				Endpoint:               openaibedrock.EndpointMantle,
				AWSRegion:              region,
				AWSCredentialsProvider: credentials,
				BaseURL:                baseURL,
			},
		},
	}
}

var errMantleInitialization = errors.New("gateway: unable to initialize Bedrock Mantle")

type mantleModel struct {
	modelID string
	client  *http.Client
	config  mantle.Config

	mu    sync.Mutex
	model provider.LanguageModel
}

func (m *mantleModel) SpecificationVersion() string               { return "v4" }
func (m *mantleModel) Provider() string                           { return "bedrock-mantle.responses" }
func (m *mantleModel) ModelID() string                            { return m.modelID }
func (m *mantleModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }

func (m *mantleModel) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	model, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	return model.DoGenerate(ctx, opts)
}

func (m *mantleModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	model, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	return model.DoStream(ctx, opts)
}

func (m *mantleModel) open(ctx context.Context) (provider.LanguageModel, error) {
	m.mu.Lock()
	model := m.model
	m.mu.Unlock()
	if model != nil {
		return model, nil
	}
	model, err := mantle.NewResponses(ctx, m.modelID, m.config, option.WithHTTPClient(m.client), option.WithMaxRetries(0))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errMantleInitialization
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.model == nil {
		m.model = model
	}
	return m.model, nil
}
