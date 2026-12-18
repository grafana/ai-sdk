package nativemodel

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/bedrock"
)

var errWorkloadCredentials = errors.New("gateway: Bedrock workload credentials are unavailable")

type bedrockWorkload struct {
	mu       sync.Mutex
	provider aws.CredentialsProvider
	load     func(context.Context) (aws.CredentialsProvider, error)
}

// NewBedrockWorkload prepares the lazy credential chain of a Bedrock instance.
func NewBedrockWorkload(region string) aws.CredentialsProvider {
	return &bedrockWorkload{load: func(ctx context.Context) (aws.CredentialsProvider, error) {
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
		return cfg.Credentials, err
	}}
}

func (w *bedrockWorkload) Retrieve(ctx context.Context) (aws.Credentials, error) {
	if err := ctx.Err(); err != nil {
		return aws.Credentials{}, err
	}
	w.mu.Lock()
	chain := w.provider
	w.mu.Unlock()
	if chain == nil {
		loaded, err := w.load(ctx)
		if ctx.Err() != nil {
			return aws.Credentials{}, ctx.Err()
		}
		if err != nil || loaded == nil {
			return aws.Credentials{}, errWorkloadCredentials
		}
		w.mu.Lock()
		if w.provider == nil {
			w.provider = loaded
		}
		chain = w.provider
		w.mu.Unlock()
	}
	creds, err := chain.Retrieve(ctx)
	if ctx.Err() != nil {
		return aws.Credentials{}, ctx.Err()
	}
	if err != nil || !creds.HasKeys() {
		return aws.Credentials{}, errWorkloadCredentials
	}
	return creds, nil
}

// BedrockAuthority returns the native Runtime authority for a validated region.
func BedrockAuthority(region string) string {
	return "bedrock-runtime." + region + "." + bedrockPartitionSuffix(region)
}

// BedrockControlPlaneAuthority returns the regional authority for a checked AWS region.
func BedrockControlPlaneAuthority(region string) string {
	return "bedrock." + region + "." + bedrockPartitionSuffix(region)
}

func bedrockPartitionSuffix(region string) string {
	for _, partition := range []struct{ prefix, suffix string }{
		{"cn-", "amazonaws.com.cn"},
		{"us-iso-", "c2s.ic.gov"},
		{"us-isob-", "sc2s.sgov.gov"},
		{"eu-isoe-", "cloud.adc-e.uk"},
		{"us-isof-", "csp.hci.ic.gov"},
		{"eusc-", "amazonaws.eu"},
	} {
		if strings.HasPrefix(region, partition.prefix) {
			return partition.suffix
		}
	}
	return "amazonaws.com"
}

// NewBedrock constructs a regional Bedrock Converse candidate over the shared client.
func NewBedrock(region, modelID string, client *http.Client, credentials aws.CredentialsProvider) provider.LanguageModel {
	authority := BedrockAuthority(region)
	model := bedrock.New(modelID,
		bedrock.WithRegion(region),
		bedrock.WithBaseURL("https://"+authority),
		bedrock.WithSigningService("bedrock"),
		bedrock.WithSigV4Only(),
		bedrock.WithMappedRequestProtection(),
		bedrock.WithStreamExceptionTransform(protectBedrockException),
		bedrock.WithCredentials(aws.CredentialsProviderFunc(func(ctx context.Context) (aws.Credentials, error) {
			creds, err := credentials.Retrieve(ctx)
			if err == nil {
				if evidence, ok := ctx.Value(bedrockEvidenceKey{}).(*bedrockEvidence); ok {
					evidence.add(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken)
				}
			}
			return creds, err
		})),
		bedrock.WithHTTPClient(client),
	)
	return bedrockModel{LanguageModel: model, authority: authority}
}

type bedrockModel struct {
	provider.LanguageModel
	authority string
	mantleURL string
}

func (m bedrockModel) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	if err := validateBedrockHeaders(options.Headers); err != nil {
		return nil, err
	}
	ctx, evidence := m.attempt(ctx, false)
	result, err := m.LanguageModel.DoGenerate(ctx, options)
	if err != nil {
		return nil, m.failure(evidence, err)
	}
	if m.mantleURL != "" {
		evidence.mantleMetadata(result.ProviderMetadata)
	}
	if result.Response != nil {
		result.Response.Headers = evidence.headers(result.Response.Headers)
		result.Response.ID = evidence.text(result.Response.ID)
	}
	return result, nil
}

func (m bedrockModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	if err := validateBedrockHeaders(options.Headers); err != nil {
		return nil, err
	}
	ctx, evidence := m.attempt(ctx, true)
	result, err := m.LanguageModel.DoStream(ctx, options)
	if err != nil {
		return nil, m.failure(evidence, err)
	}
	if result.Response != nil {
		result.Response.Headers = evidence.headers(result.Response.Headers)
	}
	parts := result.Stream
	output := make(chan provider.StreamPart)
	go func() {
		defer close(output)
		for part := range parts {
			if m.mantleURL != "" {
				part = evidence.mantlePart(part)
			} else {
				part = evidence.streamPart(part)
			}
			select {
			case output <- part:
			case <-ctx.Done():
				return
			}
		}
	}()
	result.Stream = output
	return result, nil
}

func (m bedrockModel) failure(evidence *bedrockEvidence, err error) error {
	if m.mantleURL != "" {
		var api *provider.APICallError
		if errors.As(err, &api) {
			return evidence.mantleError(api)
		}
		return err
	}
	return evidence.failure(err)
}

func (m bedrockModel) attempt(ctx context.Context, stream bool) (context.Context, *bedrockEvidence) {
	evidence := &bedrockEvidence{}
	ctx = context.WithValue(ctx, bedrockEvidenceKey{}, evidence)
	if m.mantleURL != "" {
		return outbound.WithMantleRequest(ctx, m.mantleURL, stream, evidence.onSigned), evidence
	}
	return outbound.WithBedrockRequest(ctx, m.authority, stream, evidence.onSigned), evidence
}

func validateBedrockHeaders(headers map[string]string) error {
	for name := range headers {
		name = strings.ToLower(name)
		if sensitiveBedrockHeader(name) {
			return catalog.ErrUnsupportedRequest
		}
		switch name {
		case "idempotency-key", "x-idempotency-key", "content-length", "content-type",
			"content-encoding", "transfer-encoding", "accept-encoding", "host", "connection", "trailer", "upgrade", "expect":
			return catalog.ErrUnsupportedRequest
		}
	}
	return nil
}
