package byok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/nativemodel"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"golang.org/x/oauth2"
	"k8s.io/apimachinery/pkg/util/validation"
)

const vertexTokenEndpoint = "https://oauth2.googleapis.com/token"

var vertexProjectSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type vertexRequestAccount struct {
	Project           string                   `json:"project"`
	Location          string                   `json:"location"`
	GoogleCredentials vertexRequestCredentials `json:"googleCredentials"`
	APIKey            string                   `json:"apiKey"`
	BaseURL           string                   `json:"baseURL"`
	Auth              string                   `json:"auth"`
	ModelMappings     []json.RawMessage        `json:"modelMappings"`
}

type vertexRequestCredentials struct {
	ClientEmail string `json:"clientEmail"`
	PrivateKey  string `json:"privateKey"`
	TokenURI    string `json:"tokenUri"`
	RawTokenURI string `json:"token_uri"`
}

func resolveVertexAccounts(ctx context.Context, accounts []vertexRequestAccount, validateKey func(project, location, document string) error) ([]account, error) {
	if len(accounts) == 0 {
		return nil, fmt.Errorf("%w: gateway.byok requires at least one account per provider", ErrInvalidRequest)
	}
	resolved := make([]account, len(accounts))
	for i, a := range accounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		credentials := a.GoogleCredentials
		if a.APIKey != "" || a.BaseURL != "" || a.Auth != "" || credentials.TokenURI != "" || credentials.RawTokenURI != "" || len(a.ModelMappings) != 0 {
			return nil, fmt.Errorf("%w: vertex does not support other account sources, endpoints or mappings", ErrInvalidRequest)
		}
		if !vertexProjectSegment.MatchString(a.Project) || len(validation.IsDNS1123Label(a.Location)) != 0 {
			return nil, fmt.Errorf("%w: vertex requires valid project and location", ErrInvalidRequest)
		}
		document, err := json.Marshal(struct {
			Type        string `json:"type"`
			ClientEmail string `json:"client_email"`
			PrivateKey  string `json:"private_key"`
			TokenURI    string `json:"token_uri"`
		}{Type: "service_account", ClientEmail: credentials.ClientEmail, PrivateKey: credentials.PrivateKey, TokenURI: vertexTokenEndpoint})
		if err != nil {
			return nil, fmt.Errorf("%w: vertex requires valid googleCredentials.clientEmail and privateKey", ErrInvalidRequest)
		}
		key := string(document)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err = validateKey(a.Project, a.Location, key)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, fmt.Errorf("%w: vertex requires valid googleCredentials.clientEmail and privateKey", ErrInvalidRequest)
		}
		resolved[i] = account{vertex: config.ResolvedVertex{
			Auth: config.VertexServiceAccount, Project: a.Project, Location: a.Location, ServiceAccountKey: key,
		}}
	}
	return resolved, nil
}

type vertexCandidate struct {
	account   config.ResolvedVertex
	publisher config.VertexPublisher
	modelID   string
	client    *http.Client
}

func (m vertexCandidate) SpecificationVersion() string               { return "v4" }
func (m vertexCandidate) Provider() string                           { return string(Vertex) }
func (m vertexCandidate) ModelID() string                            { return m.modelID }
func (m vertexCandidate) SupportedURLs() map[string][]*regexp.Regexp { return nil }

func (m vertexCandidate) DoGenerate(ctx context.Context, options provider.CallOptions) (*provider.GenerateResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	inner, err := nativemodel.NewVertex(ctx, m.account, m.publisher, m.modelID, m.client)
	if err != nil {
		return nil, vertexAttemptConstructionError(ctx)
	}
	result, err := inner.DoGenerate(ctx, options)
	return result, vertexExchangeError(ctx, err)
}

func (m vertexCandidate) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	inner, err := nativemodel.NewVertex(ctx, m.account, m.publisher, m.modelID, m.client)
	if err != nil {
		return nil, vertexAttemptConstructionError(ctx)
	}
	result, err := inner.DoStream(ctx, options)
	return result, vertexExchangeError(ctx, err)
}

func vertexAttemptConstructionError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	retryable := false
	return provider.NewAPICallError(provider.APICallErrorOptions{Message: "gateway vertex: constructing validated account failed", IsRetryable: &retryable})
}

func vertexExchangeError(ctx context.Context, err error) error {
	if !errors.Is(err, anthropic.ErrVertexTokenSource) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) || vertexExchangeTimedOut(err) {
		return context.DeadlineExceeded
	}
	const message = "upstream token exchange failed"
	var retryable bool
	switch {
	case isVertexAccountRejection(err):
		retryable = true
	default:
		if api, ok := errors.AsType[*provider.APICallError](err); ok && api != nil {
			retryable = api.IsRetryable
		} else if oauth, ok := errors.AsType[*oauth2.RetrieveError](err); ok && oauth != nil && oauth.Response != nil {
			retryable = provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: oauth.Response.StatusCode}).IsRetryable
		}
	}
	return provider.NewAPICallError(provider.APICallErrorOptions{Message: message, IsRetryable: &retryable})
}

func vertexExchangeTimedOut(err error) bool {
	if request, ok := errors.AsType[*url.Error](err); ok && request != nil {
		err = request.Err
	}
	cause, ok := errors.AsType[net.Error](err)
	return ok && cause.Timeout()
}

func isVertexAccountRejection(err error) bool {
	oauth, ok := errors.AsType[*oauth2.RetrieveError](err)
	if !ok || oauth == nil {
		return false
	}
	const invalidGrant = "invalid_grant"
	if oauth.ErrorCode != "" {
		return oauth.ErrorCode == invalidGrant
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(oauth.Body, &fields) != nil {
		return false
	}
	var code string
	return json.Unmarshal(fields["error"], &code) == nil && code == invalidGrant
}
