package nativemodel

import (
	"errors"
	"net/http"
	"strings"

	anthropicoption "github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
	anthropicprovider "github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/grafana/ai-sdk/providers/azure"
	"github.com/grafana/ai-sdk/providers/azure/foundry"
	openaiprovider "github.com/grafana/ai-sdk/providers/openai"
	openaisdk "github.com/openai/openai-go/v4"
	openaioption "github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
)

const (
	AnthropicBaseURL = "https://api.anthropic.com"
	OpenAIBaseURL    = "https://api.openai.com/v1"
)

// DefaultBaseURL returns the native endpoint of a provider type, or "" for a
// type without one, such as openai-compatible.
func DefaultBaseURL(providerType string) string {
	switch providerType {
	case "anthropic":
		return AnthropicBaseURL
	case "openai":
		return OpenAIBaseURL
	}
	return ""
}

var errOpenAIRequiresHTTPS = errors.New("must use HTTPS for native OpenAI")

// ValidateEndpointScheme checks the provider policy for a validated base URL.
func ValidateEndpointScheme(providerType, baseURL string) error {
	if providerType == "openai" && baseURL != "" {
		scheme, _, _ := strings.Cut(baseURL, ":")
		if !strings.EqualFold(scheme, "https") {
			return errOpenAIRequiresHTTPS
		}
	}
	return nil
}

type Config struct {
	APIKey       string `json:"apiKey"`
	BaseURL      string `json:"baseURL,omitempty"`
	Organization string `json:"organization,omitempty"`
	Project      string `json:"project,omitempty"`
}

func NewAnthropic(config Config, modelID string, client *http.Client) provider.LanguageModel {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = AnthropicBaseURL
	}
	model := anthropicprovider.New(config.APIKey, modelID, anthropicprovider.WithRequestOptions(
		anthropicoption.WithBaseURL(baseURL),
		anthropicoption.WithHTTPClient(client),
		anthropicoption.WithMaxRetries(0),
	))
	return anthropicModel{LanguageModel: model}
}

func NewFoundry(config Config, modelID, deployment string, client *http.Client) (provider.LanguageModel, error) {
	model, err := azure.NewAnthropic(foundry.Config{APIKey: config.APIKey, BaseURL: config.BaseURL}, modelID, deployment, anthropicprovider.WithRequestOptions(
		anthropicoption.WithHTTPClient(client),
		anthropicoption.WithMaxRetries(0),
	))
	if err != nil {
		return nil, err
	}
	return anthropicModel{LanguageModel: model}, nil
}

func NewOpenAI(config Config, modelID string, client *http.Client) provider.LanguageModel {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = OpenAIBaseURL
	}
	options := []openaioption.RequestOption{
		openaioption.WithAPIKey(config.APIKey),
		openaioption.WithBaseURL(baseURL),
		openaioption.WithHTTPClient(client),
		openaioption.WithMaxRetries(0),
	}
	if config.Organization != "" {
		options = append(options, openaioption.WithOrganization(config.Organization))
	}
	if config.Project != "" {
		options = append(options, openaioption.WithProject(config.Project))
	}
	service := responses.NewResponseService(options...)
	return openaiprovider.NewResponsesWithClient(openaisdk.Client{Responses: service}, modelID)
}
