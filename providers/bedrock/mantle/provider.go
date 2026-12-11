package mantle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/grafana/ai-sdk/provider"
	openaiprovider "github.com/grafana/ai-sdk/providers/openai"
	openaibedrock "github.com/openai/openai-go/v3/bedrock"
	"github.com/openai/openai-go/v3/option"
)

const responsesProviderName = "bedrock-mantle.responses"

// AWS assigns compatibility routes per exact model ID rather than model
// family. Before changing this allowlist, verify the model card's Programmatic
// Access endpoint and update TestNewResponses_DefaultRoutes with the same ID.
var openAICompatibilityPathModels = map[string]struct{}{
	"openai.gpt-6-astra":               {},
	"openai.gpt-6-sol":                 {},
	"openai.gpt-6-luna":                {},
	"google.gemma-4-26b-a4b":           {},
	"google.gemma-4-31b":               {},
	"google.gemma-4-e2b":               {},
	"openai.gpt-5.4":                   {},
	"openai.gpt-5.5":                   {},
	"openai.gpt-5.6-cyber":             {},
	"openai.gpt-5.6-luna":              {},
	"openai.gpt-5.6-sol":               {},
	"openai.gpt-5.6-terra":             {},
	"openai.gpt-daybreak-blue-5.6-sol": {},
	"xai.grok-4.3":                     {},
	"xai.grok-4.6":                     {},
}

// Config configures Bedrock Mantle routing and authentication.
//
// Authentication is selected in this order: explicit bearer configuration,
// explicit AWS configuration, AWS_BEARER_TOKEN_BEDROCK, then the standard AWS
// credential chain. Explicit authentication modes are mutually exclusive.
type Config = openaibedrock.Config

// TokenProvider resolves a Bedrock bearer credential before each request
// attempt, allowing expiring credentials to be refreshed for retries.
type TokenProvider = openaibedrock.TokenProvider

// NewResponses constructs a language model for Bedrock Mantle's
// OpenAI-compatible Responses API.
//
// Generic client options such as option.WithHTTPClient, option.WithMaxRetries,
// and option.WithHeader may be supplied in clientOpts. Authentication and the
// base URL must be configured through Config so the official Bedrock client can
// validate and finalize every request safely. When Config.BaseURL is empty,
// generic Mantle models use /v1 and models with a documented compatibility-path
// exception use /openai/v1.
func NewResponses(ctx context.Context, modelID string, cfg Config, clientOpts ...option.RequestOption) (provider.LanguageModel, error) {
	if ctx == nil {
		return nil, errors.New("bedrock mantle: nil context")
	}
	if err := applyDefaultBaseURL(ctx, modelID, &cfg); err != nil {
		return nil, err
	}

	client, err := openaibedrock.NewClient(ctx, cfg, clientOpts...)
	if err != nil {
		return nil, fmt.Errorf("bedrock mantle: create client: %w", err)
	}
	opts := []openaiprovider.Option{
		openaiprovider.WithProviderName(responsesProviderName),
		openaiprovider.WithWebSearchSourcesIncludeSupport(false),
	}
	if modelID == "openai.gpt-6-luna" {
		opts = append(opts, openaiprovider.WithDefaultReasoningSummary(""))
	}
	return openaiprovider.NewResponsesWithClient(
		client,
		modelID,
		opts...,
	), nil
}

func applyDefaultBaseURL(ctx context.Context, modelID string, cfg *Config) error {
	if cfg.AWSRegion != "" {
		cfg.AWSRegion = strings.TrimSpace(cfg.AWSRegion)
		if cfg.AWSRegion == "" {
			return errors.New("bedrock mantle: AWS region must not be empty")
		}
	}
	if cfg.AWSProfile != "" {
		cfg.AWSProfile = strings.TrimSpace(cfg.AWSProfile)
		if cfg.AWSProfile == "" {
			return errors.New("bedrock mantle: AWS profile must not be empty")
		}
	}
	if cfg.BaseURL != "" || strings.TrimSpace(os.Getenv("AWS_BEDROCK_BASE_URL")) != "" {
		return nil
	}

	region := cfg.AWSRegion
	if region == "" {
		loadOptions := make([]func(*awsconfig.LoadOptions) error, 0, 1)
		if cfg.AWSProfile != "" {
			loadOptions = append(loadOptions, awsconfig.WithSharedConfigProfile(cfg.AWSProfile))
		}
		awsConfig, err := awsconfig.LoadDefaultConfig(ctx, loadOptions...)
		if err != nil {
			return fmt.Errorf("bedrock mantle: resolve AWS region: %w", err)
		}
		region = strings.TrimSpace(awsConfig.Region)
	}
	if region == "" {
		return errors.New("bedrock mantle: AWS region is required for endpoint resolution")
	}

	cfg.AWSRegion = region
	cfg.BaseURL = RegionalBaseURL(region, modelID)
	return nil
}

// RegionalBaseURL returns the native Mantle base URL for a validated AWS region
// and model ID, independently of environment overrides.
func RegionalBaseURL(region, modelID string) string {
	path := "/v1"
	if _, ok := openAICompatibilityPathModels[modelID]; ok {
		path = "/openai/v1"
	}
	return fmt.Sprintf("https://bedrock-mantle.%s.api.aws%s", region, path)
}
