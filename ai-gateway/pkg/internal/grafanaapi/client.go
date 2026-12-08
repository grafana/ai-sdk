package grafanaapi

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-openapi/strfmt"
	gclient "github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-openapi-client-go/client/access_control"
	"github.com/grafana/grafana-openapi-client-go/client/service_accounts"
	"github.com/grafana/grafana-openapi-client-go/models"
	"k8s.io/client-go/rest"
)

const (
	// RequestTimeout bounds one Grafana API request.
	RequestTimeout = 15 * time.Second
	// maxResponseBytes bounds a response body the client decodes.
	maxResponseBytes = 1 << 20
	// maxErrorMessageBytes bounds the Grafana message an error carries.
	maxErrorMessageBytes = 256
	// searchPageSize is the number of service accounts one search returns.
	searchPageSize = 1000
	// basicRoleNone is the basic role of the accounts the Gateway creates.
	basicRoleNone = "None"
)

// Errors a caller can act on. Each wraps Grafana's own short message when it
// has one. Every other failure is an error that names the status.
var (
	// ErrNamespace reports that the credentials do not serve the namespace.
	ErrNamespace = errors.New("grafanaapi: the namespace is not served by the credentials")
	// ErrNotFound reports that Grafana has no such object, or no such API.
	ErrNotFound = errors.New("grafanaapi: not found")
	// ErrUnauthorized reports that Grafana did not accept the credentials.
	ErrUnauthorized = errors.New("grafanaapi: Grafana did not accept the credentials")
	// ErrForbidden reports that the credentials lack a permission.
	ErrForbidden = errors.New("grafanaapi: Grafana refused the credentials a permission")
	// ErrAlreadyExists reports that Grafana refused to create a service account
	// because another has the same login.
	ErrAlreadyExists = errors.New("grafanaapi: a service account with the same login exists")
	// ErrExpiryRefused reports that Grafana refused a token because of the
	// instance's limits on token lifetime.
	ErrExpiryRefused = errors.New("grafanaapi: Grafana refused the token's expiry")
)

// Credentials authenticates a request to the Grafana API for one route
// namespace, or returns [ErrNamespace] when it does not serve it.
type Credentials interface {
	Authenticate(ctx context.Context, namespace string, request *http.Request) error
}

// Account is a Grafana service account.
type Account struct {
	ID       int64
	Name     string
	OrgID    int64
	Role     string
	Disabled bool
	// External reports an account Grafana manages for an app or plugin.
	External bool
}

// Token is a service account token. The secret is never part of it.
type Token struct {
	ID         int64
	Name       string
	Created    time.Time
	LastUsedAt *time.Time
	Expiration *time.Time
	Expired    bool
	Revoked    bool
}

// Role is a role assigned to a service account.
type Role struct {
	UID  string
	Name string
}

// NewToken is a created token with its secret, which Grafana returns once.
type NewToken struct {
	ID     int64
	Name   string
	Secret string
}

// Client calls the Grafana HTTP API with credentials per namespace. It wraps
// the generated Grafana OpenAPI client, adding what it does not: credentials
// per namespace, no redirects, bounded responses, and the sentinel errors above.
type Client struct {
	api *gclient.GrafanaHTTPAPI
}

// ValidateURL returns the canonical form of an URL the Gateway sends a
// credential to, such as the Grafana API base URL or the token exchange: an
// absolute http or https URL without credentials, query or fragment, and
// without a trailing slash.
func ValidateURL(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || strings.ContainsAny(raw, "?#") {
		return "", errors.New("grafanaapi: the URL must be an absolute http or https URL without credentials, query or fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed.String(), nil
}

// NewClient returns a client for the Grafana API at baseURL. A nil HTTP client
// gets the defaults of [NewHTTPClient].
func NewClient(baseURL string, httpClient *http.Client, credentials Credentials) (*Client, error) {
	if credentials == nil {
		return nil, errors.New("grafanaapi: credentials are required")
	}
	api, err := newAPI(baseURL, httpClient, func(request *http.Request) error {
		return credentials.Authenticate(request.Context(), namespaceOf(request.Context()), request)
	})
	if err != nil {
		return nil, err
	}
	return &Client{api: api}, nil
}

// NewHTTPClient returns an HTTP client for requests that carry a credential: it
// has a timeout, never follows a redirect, and verifies certificates against
// the certificate authority file when there is one and the system roots
// otherwise. It never skips verification.
func NewHTTPClient(caFile string) (*http.Client, error) {
	client := &http.Client{}
	if caFile != "" {
		tlsConfig, err := rest.TLSConfigFor(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CAFile: caFile}})
		if err != nil {
			return nil, errors.New("grafanaapi: reading the certificate authority file")
		}
		client.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	}
	return noRedirects(client), nil
}

func noRedirects(client *http.Client) *http.Client {
	var copied http.Client
	if client != nil {
		copied = *client
	}
	if copied.Timeout == 0 {
		copied.Timeout = RequestTimeout
	}
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copied
}

// SearchServiceAccounts returns the service accounts whose name or login
// contains query. A search that matches more accounts than one page holds is
// an error, never a partial answer.
func (c *Client) SearchServiceAccounts(ctx context.Context, namespace, query string) ([]Account, error) {
	perPage := int64(searchPageSize)
	params := service_accounts.NewSearchOrgServiceAccountsWithPagingParamsWithContext(withNamespace(ctx, namespace)).
		WithQuery(&query).WithPerpage(&perPage)
	response, err := c.api.ServiceAccounts.SearchOrgServiceAccountsWithPaging(params)
	if err != nil {
		return nil, mapError(err, nil)
	}
	found := response.GetPayload()
	if found.TotalCount > int64(len(found.ServiceAccounts)) {
		return nil, errors.New("grafanaapi: the service account search has more matches than one page")
	}
	accounts := make([]Account, 0, len(found.ServiceAccounts))
	for _, account := range found.ServiceAccounts {
		if account != nil {
			accounts = append(accounts, accountOf(account))
		}
	}
	return accounts, nil
}

// CreateServiceAccount creates a service account with the basic role None and
// returns it as Grafana's answer describes it, with its basic role and state. It
// returns [ErrAlreadyExists] when Grafana refuses the name because another
// account has the same login.
func (c *Client) CreateServiceAccount(ctx context.Context, namespace, name string) (Account, error) {
	params := service_accounts.NewCreateServiceAccountParamsWithContext(withNamespace(ctx, namespace)).
		WithBody(&models.CreateServiceAccountForm{Name: name, Role: basicRoleNone})
	response, err := c.api.ServiceAccounts.CreateServiceAccount(params)
	if err != nil {
		return Account{}, mapError(err, refusedAsExisting)
	}
	account := response.GetPayload()
	if account.ID < 1 {
		return Account{}, errors.New("grafanaapi: Grafana returned no service account ID")
	}
	return accountOf(account), nil
}

// ServiceAccountRoles returns the roles assigned to the service account
// directly. Basic roles are not among them.
func (c *Client) ServiceAccountRoles(ctx context.Context, namespace string, id int64) ([]Role, error) {
	params := access_control.NewListUserRolesParamsWithContext(withNamespace(ctx, namespace)).WithUserID(id)
	response, err := c.api.AccessControl.ListUserRoles(params)
	if err != nil {
		return nil, mapError(err, nil)
	}
	roles := make([]Role, 0, len(response.GetPayload()))
	for _, role := range response.GetPayload() {
		if role != nil {
			roles = append(roles, Role{UID: value(role.UID), Name: value(role.Name)})
		}
	}
	return roles, nil
}

// AddServiceAccountRole assigns the role with this UID to the service account.
// It needs only the permission to add roles, and removes none.
func (c *Client) AddServiceAccountRole(ctx context.Context, namespace string, id int64, roleUID string) error {
	params := access_control.NewAddUserRoleParamsWithContext(withNamespace(ctx, namespace)).
		WithUserID(id).WithBody(&models.AddUserRoleCommand{RoleUID: roleUID})
	_, err := c.api.AccessControl.AddUserRoleWithParams(params)
	return mapError(err, nil)
}

// RoleAssignmentAvailable reports whether Grafana has the role assignment API.
// Grafana OSS answers 404; Enterprise and Cloud answer, or refuse the
// Gateway's account, which still proves the endpoint exists. Only the status
// of the answer counts, so a body of a shape the generated model does not
// expect is not a failure.
func (c *Client) RoleAssignmentAvailable(ctx context.Context, namespace string) (bool, error) {
	_, err := c.api.AccessControl.GetAccessControlStatusWithParams(
		access_control.NewGetAccessControlStatusParamsWithContext(withNamespace(ctx, namespace)), statusOnly)
	err = mapError(err, nil)
	switch {
	case err == nil, errors.Is(err, ErrForbidden):
		return true, nil
	case errors.Is(err, ErrNotFound):
		return false, nil
	default:
		return false, err
	}
}

// ListTokens returns the tokens of a service account.
func (c *Client) ListTokens(ctx context.Context, namespace string, id int64) ([]Token, error) {
	params := service_accounts.NewListTokensParamsWithContext(withNamespace(ctx, namespace)).WithServiceAccountID(id)
	response, err := c.api.ServiceAccounts.ListTokensWithParams(params)
	if err != nil {
		return nil, mapError(err, nil)
	}
	tokens := make([]Token, 0, len(response.GetPayload()))
	for _, token := range response.GetPayload() {
		if token == nil {
			continue
		}
		tokens = append(tokens, Token{
			ID: token.ID, Name: token.Name, Created: time.Time(token.Created),
			LastUsedAt: timeOf(token.LastUsedAt), Expiration: timeOf(token.Expiration),
			Expired: token.HasExpired, Revoked: token.IsRevoked,
		})
	}
	return tokens, nil
}

// CreateToken creates a token that expires after expiresIn, or never when it
// is zero. It returns [ErrExpiryRefused], wrapping Grafana's message, when the
// instance's limits on token lifetime refuse the token. The secret is returned
// once and is never logged.
func (c *Client) CreateToken(ctx context.Context, namespace string, id int64, name string, expiresIn time.Duration) (NewToken, error) {
	params := service_accounts.NewCreateTokenParamsWithContext(withNamespace(ctx, namespace)).
		WithServiceAccountID(id).
		WithBody(&models.AddServiceAccountTokenCommand{Name: name, SecondsToLive: int64(expiresIn / time.Second)})
	response, err := c.api.ServiceAccounts.CreateToken(params)
	if err != nil {
		return NewToken{}, mapError(err, refusedExpiry)
	}
	created := response.GetPayload()
	if created.ID < 1 || created.Key == "" {
		return NewToken{}, errors.New("grafanaapi: Grafana returned no token")
	}
	return NewToken{ID: created.ID, Name: created.Name, Secret: created.Key}, nil
}

// DeleteToken revokes a token by deleting it.
func (c *Client) DeleteToken(ctx context.Context, namespace string, id, tokenID int64) error {
	params := service_accounts.NewDeleteTokenParamsWithContext(withNamespace(ctx, namespace)).
		WithServiceAccountID(id).WithTokenID(tokenID)
	_, err := c.api.ServiceAccounts.DeleteTokenWithParams(params)
	return mapError(err, nil)
}

func accountOf(account *models.ServiceAccountDTO) Account {
	return Account{
		ID: account.ID, Name: account.Name, OrgID: account.OrgID, Role: account.Role,
		Disabled: account.IsDisabled, External: account.IsExternal,
	}
}

// timeOf returns nil for the zero time, which is how the generated model
// holds a timestamp that Grafana answers as null.
func timeOf(at strfmt.DateTime) *time.Time {
	if at.IsZero() {
		return nil
	}
	converted := time.Time(at)
	return &converted
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// RoleUID is the UID Grafana gives a registered role: the name's first
// segment, an underscore and the unpadded URL-safe base64 of the SHA-1 of the
// name. The hash derives an identifier; it protects nothing.
func RoleUID(name string) string {
	prefix, _, _ := strings.Cut(name, ":")
	digest := sha1.Sum([]byte(name))
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(digest[:])
}
