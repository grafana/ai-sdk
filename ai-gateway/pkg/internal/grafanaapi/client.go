package grafanaapi

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
)

var (
	// ErrNamespace reports that the credentials do not serve the namespace.
	ErrNamespace = errors.New("grafanaapi: the namespace is not served by the credentials")
	// ErrNotFound reports that Grafana has no such object.
	ErrNotFound = errors.New("grafanaapi: not found")
)

// StatusError is a refusal or failure Grafana answered with a status. Its
// message is Grafana's own short message, bounded.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("grafanaapi: Grafana answered %d", e.Status)
	}
	return fmt.Sprintf("grafanaapi: Grafana answered %d: %s", e.Status, e.Message)
}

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

// Client calls the Grafana HTTP API with credentials per namespace.
type Client struct {
	base        *url.URL
	http        *http.Client
	credentials Credentials
}

// ValidateBaseURL returns the canonical form of the Grafana API base URL: an
// absolute http or https URL without credentials, query or fragment, and
// without a trailing slash.
func ValidateBaseURL(raw string) (string, error) {
	parsed, err := parseBaseURL(raw)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || strings.ContainsAny(raw, "?#") {
		return nil, errors.New("grafanaapi: the base URL must be an absolute http or https URL without credentials, query or fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed, nil
}

// NewClient returns a client for the Grafana API at baseURL. The HTTP client
// must not follow redirects; a nil client gets one with the request timeout.
func NewClient(baseURL string, httpClient *http.Client, credentials Credentials) (*Client, error) {
	base, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if credentials == nil {
		return nil, errors.New("grafanaapi: credentials are required")
	}
	return &Client{base: base, http: noRedirects(httpClient), credentials: credentials}, nil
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

type accountJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	OrgID      int64  `json:"orgId"`
	Role       string `json:"role"`
	IsDisabled bool   `json:"isDisabled"`
	IsExternal bool   `json:"isExternal"`
}

func (a accountJSON) account() Account {
	return Account{ID: a.ID, Name: a.Name, OrgID: a.OrgID, Role: a.Role, Disabled: a.IsDisabled, External: a.IsExternal}
}

// SearchServiceAccounts returns the service accounts whose name or login
// contains query. A search that matches more accounts than one page holds is
// an error, never a partial answer.
func (c *Client) SearchServiceAccounts(ctx context.Context, namespace, query string) ([]Account, error) {
	var found struct {
		TotalCount      int64         `json:"totalCount"`
		ServiceAccounts []accountJSON `json:"serviceAccounts"`
	}
	values := url.Values{"query": {query}, "perpage": {strconv.Itoa(searchPageSize)}}
	if err := c.do(ctx, namespace, http.MethodGet, "/api/serviceaccounts/search?"+values.Encode(), nil, &found); err != nil {
		return nil, err
	}
	if found.TotalCount > int64(len(found.ServiceAccounts)) {
		return nil, errors.New("grafanaapi: the service account search has more matches than one page")
	}
	accounts := make([]Account, len(found.ServiceAccounts))
	for i, account := range found.ServiceAccounts {
		accounts[i] = account.account()
	}
	return accounts, nil
}

// GetServiceAccount returns one service account.
func (c *Client) GetServiceAccount(ctx context.Context, namespace string, id int64) (Account, error) {
	var account accountJSON
	if err := c.do(ctx, namespace, http.MethodGet, "/api/serviceaccounts/"+strconv.FormatInt(id, 10), nil, &account); err != nil {
		return Account{}, err
	}
	if account.ID != id {
		return Account{}, errors.New("grafanaapi: Grafana returned another service account")
	}
	return account.account(), nil
}

// CreateServiceAccount creates a service account with the basic role None.
func (c *Client) CreateServiceAccount(ctx context.Context, namespace, name string) (Account, error) {
	var account accountJSON
	if err := c.do(ctx, namespace, http.MethodPost, "/api/serviceaccounts", map[string]any{"name": name, "role": "None"}, &account); err != nil {
		return Account{}, err
	}
	if account.ID < 1 {
		return Account{}, errors.New("grafanaapi: Grafana returned no service account ID")
	}
	return account.account(), nil
}

// DeleteServiceAccount deletes a service account and its tokens.
func (c *Client) DeleteServiceAccount(ctx context.Context, namespace string, id int64) error {
	return c.do(ctx, namespace, http.MethodDelete, "/api/serviceaccounts/"+strconv.FormatInt(id, 10), nil, nil)
}

// ServiceAccountRoles returns the roles assigned to the service account
// directly. Basic roles are not among them.
func (c *Client) ServiceAccountRoles(ctx context.Context, namespace string, id int64) ([]Role, error) {
	var roles []struct {
		UID  string `json:"uid"`
		Name string `json:"name"`
	}
	if err := c.do(ctx, namespace, http.MethodGet, "/api/access-control/users/"+strconv.FormatInt(id, 10)+"/roles", nil, &roles); err != nil {
		return nil, err
	}
	result := make([]Role, len(roles))
	for i, role := range roles {
		result[i] = Role{UID: role.UID, Name: role.Name}
	}
	return result, nil
}

// SetServiceAccountRoles makes the roles with these UIDs the service
// account's directly assigned roles, removing every other one.
func (c *Client) SetServiceAccountRoles(ctx context.Context, namespace string, id int64, roleUIDs []string) error {
	return c.do(ctx, namespace, http.MethodPut, "/api/access-control/users/"+strconv.FormatInt(id, 10)+"/roles",
		map[string]any{"global": false, "roleUids": roleUIDs}, nil)
}

// RoleAssignmentAvailable reports whether Grafana has the role assignment API.
// Grafana OSS answers 404; Enterprise and Cloud answer, or refuse the
// Gateway's account, which still proves the endpoint exists.
func (c *Client) RoleAssignmentAvailable(ctx context.Context, namespace string) (bool, error) {
	err := c.do(ctx, namespace, http.MethodGet, "/api/access-control/status", nil, nil)
	var status *StatusError
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrNotFound):
		return false, nil
	case errors.As(err, &status) && status.Status == http.StatusForbidden:
		return true, nil
	default:
		return false, err
	}
}

// ListTokens returns the tokens of a service account.
func (c *Client) ListTokens(ctx context.Context, namespace string, id int64) ([]Token, error) {
	var tokens []struct {
		ID         int64      `json:"id"`
		Name       string     `json:"name"`
		Created    time.Time  `json:"created"`
		LastUsedAt *time.Time `json:"lastUsedAt"`
		Expiration *time.Time `json:"expiration"`
		HasExpired bool       `json:"hasExpired"`
		IsRevoked  *bool      `json:"isRevoked"`
	}
	if err := c.do(ctx, namespace, http.MethodGet, "/api/serviceaccounts/"+strconv.FormatInt(id, 10)+"/tokens", nil, &tokens); err != nil {
		return nil, err
	}
	result := make([]Token, len(tokens))
	for i, token := range tokens {
		result[i] = Token{
			ID: token.ID, Name: token.Name, Created: token.Created, LastUsedAt: token.LastUsedAt,
			Expiration: token.Expiration, Expired: token.HasExpired, Revoked: token.IsRevoked != nil && *token.IsRevoked,
		}
	}
	return result, nil
}

// CreateToken creates a token that expires after expiresIn, or never when it
// is zero. The secret is returned once and is never logged.
func (c *Client) CreateToken(ctx context.Context, namespace string, id int64, name string, expiresIn time.Duration) (NewToken, error) {
	body := map[string]any{"name": name}
	if expiresIn > 0 {
		body["secondsToLive"] = int64(expiresIn / time.Second)
	}
	var created struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if err := c.do(ctx, namespace, http.MethodPost, "/api/serviceaccounts/"+strconv.FormatInt(id, 10)+"/tokens", body, &created); err != nil {
		return NewToken{}, err
	}
	if created.ID < 1 || created.Key == "" {
		return NewToken{}, errors.New("grafanaapi: Grafana returned no token")
	}
	return NewToken{ID: created.ID, Name: created.Name, Secret: created.Key}, nil
}

// DeleteToken revokes a token by deleting it.
func (c *Client) DeleteToken(ctx context.Context, namespace string, id, tokenID int64) error {
	return c.do(ctx, namespace, http.MethodDelete, "/api/serviceaccounts/"+strconv.FormatInt(id, 10)+"/tokens/"+strconv.FormatInt(tokenID, 10), nil, nil)
}

func (c *Client) do(ctx context.Context, namespace, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("grafanaapi: encoding the request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, reader)
	if err != nil {
		return fmt.Errorf("grafanaapi: building the request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if err := c.credentials.Authenticate(ctx, namespace, request); err != nil {
		return err
	}
	return doJSON(c.http, request, out)
}

// doJSON sends the authenticated request and decodes a successful JSON
// response into out, which may be nil.
func doJSON(client *http.Client, request *http.Request, out any) error {
	response, err := client.Do(request)
	if err != nil {
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err
		}
		return fmt.Errorf("grafanaapi: %s %s: %w", request.Method, request.URL.Path, err)
	}
	defer func() { _ = response.Body.Close() }()
	limited := io.LimitReader(response.Body, maxResponseBytes+1)
	if response.StatusCode < 200 || response.StatusCode > 299 {
		raw, _ := io.ReadAll(limited)
		return statusError(response.StatusCode, raw)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, limited)
		return nil
	}
	raw, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("grafanaapi: reading the response: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return errors.New("grafanaapi: the response is too large")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("grafanaapi: decoding the response: %w", err)
	}
	return nil
}

// statusError describes a refusal by its status and Grafana's short message:
// the message of a JSON error document, or a short plain-text body, which is
// how Grafana words some refusals. Markup and control characters are never a
// message, whichever way Grafana words it.
func statusError(status int, raw []byte) error {
	var parsed struct {
		Message string `json:"message"`
	}
	message := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &parsed) == nil {
		message = strings.TrimSpace(parsed.Message)
	}
	if !isPlainText(message) {
		message = ""
	}
	if len(message) > maxErrorMessageBytes {
		message = strings.ToValidUTF8(message[:maxErrorMessageBytes], "")
	}
	err := &StatusError{Status: status, Message: message}
	if status == http.StatusNotFound {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

func isPlainText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool { return r == '<' || unicode.IsControl(r) })
}

// RoleUID is the UID Grafana gives a registered role: the name's first
// segment, an underscore and the unpadded URL-safe base64 of the SHA-1 of the
// name. The hash derives an identifier; it protects nothing.
func RoleUID(name string) string {
	prefix, _, _ := strings.Cut(name, ":")
	digest := sha1.Sum([]byte(name))
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(digest[:])
}
