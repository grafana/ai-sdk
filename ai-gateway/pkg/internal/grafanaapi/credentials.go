package grafanaapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	gclient "github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-openapi-client-go/client/signed_in_user"
)

// AccessTokenHeader carries an exchanged access token to the Grafana API.
const AccessTokenHeader = "X-Access-Token"

// ManagedAccount authenticates as the plugin's managed service account, whose
// token Grafana gives a plugin that declares `iam` permissions. The account
// belongs to one organization, so it serves only that organization's
// namespace.
type ManagedAccount struct {
	token  string
	lookup *gclient.GrafanaHTTPAPI

	mu    sync.Mutex
	orgID int64
}

// NewManagedAccount returns credentials for the managed account's token. The
// base URL is only used to learn the account's organization.
func NewManagedAccount(baseURL, token string) (*ManagedAccount, error) {
	canonical, err := ValidateURL(baseURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(token) == "" || strings.TrimSpace(token) != token {
		return nil, errors.New("grafanaapi: the managed account token is invalid")
	}
	lookup, err := newAPI(canonical, nil, func(request *http.Request) error {
		request.Header.Set("Authorization", "Bearer "+token)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ManagedAccount{token: token, lookup: lookup}, nil
}

// Authenticate sends the token when the route namespace is the managed
// account's organization.
func (m *ManagedAccount) Authenticate(ctx context.Context, namespace string, request *http.Request) error {
	orgID, err := m.organization(ctx)
	if err != nil {
		return err
	}
	info, err := types.ParseNamespace(namespace)
	if err != nil || info.OrgID != orgID {
		return ErrNamespace
	}
	request.Header.Set("Authorization", "Bearer "+m.token)
	return nil
}

// organization returns the managed account's organization, which it reads
// once. The lookup runs outside the lock, so a slow Grafana holds up only the
// requests that wait on it, each bounded by its own context.
func (m *ManagedAccount) organization(ctx context.Context) (int64, error) {
	m.mu.Lock()
	orgID := m.orgID
	m.mu.Unlock()
	if orgID != 0 {
		return orgID, nil
	}
	response, err := m.lookup.SignedInUser.GetSignedInUserWithParams(signed_in_user.NewGetSignedInUserParamsWithContext(ctx))
	if err != nil {
		return 0, mapError(err, nil)
	}
	profile := response.GetPayload()
	if profile.OrgID < 1 {
		return 0, errors.New("grafanaapi: Grafana returned no organization for the managed account")
	}
	m.mu.Lock()
	m.orgID = profile.OrgID
	m.mu.Unlock()
	return profile.OrgID, nil
}

// TokenExchange authenticates with an access token that the plugin's access
// policy exchanges for the namespace's stack. It serves stack namespaces only.
type TokenExchange struct {
	exchanger authn.TokenExchanger
	audience  string
}

// NewTokenExchange returns credentials that exchange tokens for audience.
func NewTokenExchange(exchanger authn.TokenExchanger, audience string) (*TokenExchange, error) {
	if exchanger == nil || audience == "" {
		return nil, errors.New("grafanaapi: a token exchanger and an audience are required")
	}
	return &TokenExchange{exchanger: exchanger, audience: audience}, nil
}

// Authenticate sends an access token exchanged for the route namespace.
func (t *TokenExchange) Authenticate(ctx context.Context, namespace string, request *http.Request) error {
	info, err := types.ParseNamespace(namespace)
	if err != nil || info.StackID < 1 {
		return ErrNamespace
	}
	exchanged, err := t.exchanger.Exchange(ctx, authn.TokenExchangeRequest{Namespace: namespace, Audiences: []string{t.audience}})
	if err != nil {
		return fmt.Errorf("grafanaapi: exchanging the access token: %w", err)
	}
	if exchanged == nil || exchanged.Token == "" {
		return errors.New("grafanaapi: the token exchange returned no token")
	}
	request.Header.Set(AccessTokenHeader, exchanged.Token)
	return nil
}
