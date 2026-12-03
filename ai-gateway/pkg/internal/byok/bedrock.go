package byok

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/middleware"
	"github.com/grafana/ai-sdk/provider"
)

const defaultBedrockRegion = "us-east-1"

type bedrockAccount struct {
	AccessKeyID     string `json:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey"`
	Region          string `json:"region"`
}

type bedrockRequestAccount struct {
	requestAccount
	bedrockAccount
	SessionToken       json.RawMessage `json:"sessionToken"`
	CredentialProvider json.RawMessage `json:"credentialProvider"`
}

func validateBedrockAccounts(ctx context.Context, accounts []bedrockRequestAccount) ([]account, error) {
	if len(accounts) == 0 {
		return nil, fmt.Errorf("%w: gateway.byok requires at least one account per provider", ErrInvalidRequest)
	}
	validated := make([]account, len(accounts))
	for i, value := range accounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if value.APIKey != "" || value.Organization != "" || value.Project != "" || value.CredentialProvider != nil || len(value.ModelMappings) != 0 {
			return nil, fmt.Errorf("%w: unsupported bedrock account fields", ErrInvalidRequest)
		}
		bedrock := value.bedrockAccount
		if !bedrock.validKeys() {
			return nil, fmt.Errorf("%w: bedrock accessKeyId and secretAccessKey are required", ErrInvalidRequest)
		}
		if bedrock.Region == "" {
			bedrock.Region = defaultBedrockRegion
		}
		if !config.ValidBedrockRegion(bedrock.Region) {
			return nil, fmt.Errorf("%w: invalid bedrock region", ErrInvalidRequest)
		}
		if value.BaseURL != "" {
			native := "https://" + nativemodel.BedrockAuthority(bedrock.Region)
			if _, err := (outbound.CustomEndpoints{}).Check(value.BaseURL, native); err != nil {
				return nil, fmt.Errorf("%w: bedrock baseURL must match the native regional endpoint", ErrInvalidRequest)
			}
		}
		validated[i] = account{bedrock: bedrock}
	}
	return validated, nil
}

func (a bedrockAccount) validKeys() bool {
	return strings.TrimSpace(a.AccessKeyID) != "" && strings.TrimSpace(a.SecretAccessKey) != ""
}

func newBedrockCandidate(a bedrockAccount, model string, client *http.Client) (provider.LanguageModel, error) {
	if !a.validKeys() || !config.ValidBedrockRegion(a.Region) {
		return nil, ErrInvalidRequest
	}
	credentials := aws.Credentials{AccessKeyID: a.AccessKeyID, SecretAccessKey: a.SecretAccessKey}
	source := aws.CredentialsProviderFunc(func(ctx context.Context) (aws.Credentials, error) {
		if err := ctx.Err(); err != nil {
			return aws.Credentials{}, err
		}
		return credentials, nil
	})
	return middleware.Wrap(middleware.WrapOptions{
		Model:      nativemodel.NewBedrock(a.Region, model, client, source),
		ProviderID: string(Bedrock),
	}), nil
}
