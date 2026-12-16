package codingagentkeys

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-openapi/runtime"
	openapi "github.com/go-openapi/runtime/client"
	"github.com/grafana/authlib/types"
	gclient "github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-openapi-client-go/client/access_control"
	"github.com/grafana/grafana-openapi-client-go/client/service_accounts"
	"github.com/grafana/grafana-openapi-client-go/client/signed_in_user"
	"github.com/grafana/grafana-openapi-client-go/models"
)

var errGrafanaResponse = errors.New("coding agent keys: unexpected Grafana response")

type grafanaClient struct{ api *gclient.GrafanaHTTPAPI }

// ManagedIssuer uses the plugin's service account only within its own org.
func ManagedIssuer(root, token string, client *http.Client) Issuer {
	if token == "" {
		return nil
	}
	base, err := parseURL(root, false)
	if err != nil {
		return nil
	}
	api := newGrafanaClient(base, client, openapi.BearerToken(token))
	var cachedOrg atomic.Int64
	return func(ctx context.Context, namespace string) (Grafana, error) {
		ns, err := types.ParseNamespace(namespace)
		if err != nil || ns.OrgID < 1 || ns.StackID != 0 {
			return nil, ErrPermissionDenied
		}
		org := cachedOrg.Load()
		if org == 0 {
			response, err := api.api.SignedInUser.GetSignedInUserWithParams(signed_in_user.NewGetSignedInUserParamsWithContext(ctx))
			if err != nil {
				return nil, atStep("get_issuer_org", err)
			}
			org = response.GetPayload().OrgID
			if org < 1 {
				return nil, atStep("get_issuer_org", errGrafanaResponse)
			}
			cachedOrg.Store(org)
		}
		if ns.OrgID != org {
			return nil, ErrPermissionDenied
		}
		return api, nil
	}
}

func parseURL(raw string, httpsOnly bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") ||
		(u.Scheme != "https" && (httpsOnly || u.Scheme != "http")) {
		return nil, errGrafanaResponse
	}
	return u, nil
}

func newGrafanaClient(root *url.URL, client *http.Client, auth runtime.ClientAuthInfoWriter) *grafanaClient {
	base := url.URL{Path: path.Join(root.EscapedPath(), "api")}
	transport := openapi.NewWithClient(root.Host, base.EscapedPath(), []string{root.Scheme}, statusClient(client))
	transport.Debug = false
	transport.DefaultAuthentication = auth
	return &grafanaClient{api: gclient.New(grafanaStatusTransport{transport}, nil, nil)}
}

type grafanaStatusTransport struct{ runtime.ClientTransport }

func (t grafanaStatusTransport) Submit(op *runtime.ClientOperation) (any, error) {
	ctx, status := observeStatus(op.Context)
	copy := *op
	copy.Context = ctx
	result, err := t.ClientTransport.Submit(&copy)
	return result, withStatus(err, *status)
}

func (g *grafanaClient) GetAccount(ctx context.Context, id int64) (Account, error) {
	resp, err := g.api.ServiceAccounts.RetrieveServiceAccountWithParams(
		service_accounts.NewRetrieveServiceAccountParamsWithContext(ctx).WithServiceAccountID(id))
	if err != nil {
		return Account{}, err
	}
	a := resp.GetPayload()
	if a == nil {
		return Account{}, errGrafanaResponse
	}
	return Account{ID: a.ID, OrgID: a.OrgID, UID: a.UID, Name: a.Name}, nil
}

func (g *grafanaClient) FindAccount(ctx context.Context, name string) (Account, error) {
	var found Account
	const perPage int64 = 1000
	for page := int64(1); ; page++ {
		resp, err := g.api.ServiceAccounts.SearchOrgServiceAccountsWithPaging(
			service_accounts.NewSearchOrgServiceAccountsWithPagingParamsWithContext(ctx).WithQuery(&name).WithPage(&page))
		if err != nil {
			return Account{}, err
		}
		result := resp.GetPayload()
		for _, matched := range result.ServiceAccounts {
			if matched == nil || matched.Name != name {
				continue
			}
			if found.ID != 0 || matched.ID < 1 {
				return Account{}, ErrAccountUnusable
			}
			found = Account{ID: matched.ID, Name: matched.Name, Role: matched.Role, Disabled: matched.IsDisabled}
		}
		if page*perPage >= result.TotalCount || len(result.ServiceAccounts) == 0 {
			return found, nil
		}
	}
}

func (g *grafanaClient) CreateAccount(ctx context.Context, name string) (Account, error) {
	resp, err := g.api.ServiceAccounts.CreateServiceAccount(service_accounts.NewCreateServiceAccountParamsWithContext(ctx).
		WithBody(&models.CreateServiceAccountForm{Name: name, Role: basicRoleNone}))
	if err != nil {
		return Account{}, err
	}
	a := resp.GetPayload()
	return Account{ID: a.ID, Name: a.Name, Role: a.Role, Disabled: a.IsDisabled}, nil
}

func (g *grafanaClient) Roles(ctx context.Context, id int64) ([]string, error) {
	resp, err := g.api.AccessControl.ListUserRoles(access_control.NewListUserRolesParamsWithContext(ctx).
		WithUserID(id).WithIncludeHidden(new(true)))
	if isStatus(err, http.StatusNotFound) {
		return nil, withStatus(ErrUnsupported, http.StatusNotFound)
	}
	if forbidden, ok := errors.AsType[*access_control.ListUserRolesForbidden](err); ok {
		if payload := forbidden.GetPayload(); payload != nil && payload.Message != nil && *payload.Message == "Unlicensed" {
			return nil, withStatus(ErrUnsupported, http.StatusForbidden)
		}
	}
	if err != nil {
		return nil, err
	}
	roles := make([]string, 0, len(resp.GetPayload()))
	for _, role := range resp.GetPayload() {
		if role == nil || role.Name == nil {
			return nil, ErrAccountUnusable
		}
		roles = append(roles, *role.Name)
	}
	return roles, nil
}

func (g *grafanaClient) AddRole(ctx context.Context, id int64, uid string) error {
	_, err := g.api.AccessControl.AddUserRoleWithParams(access_control.NewAddUserRoleParamsWithContext(ctx).
		WithUserID(id).WithBody(&models.AddUserRoleCommand{RoleUID: uid}))
	return err
}

func (g *grafanaClient) Tokens(ctx context.Context, id int64) ([]Token, error) {
	resp, err := g.api.ServiceAccounts.ListTokensWithParams(service_accounts.NewListTokensParamsWithContext(ctx).WithServiceAccountID(id))
	if err != nil {
		return nil, err
	}
	var tokens []Token
	for _, token := range resp.GetPayload() {
		if token == nil || token.ID < 1 {
			return nil, errGrafanaResponse
		}
		key := Key{CreatedAt: time.Time(token.Created)}
		if last := time.Time(token.LastUsedAt); !last.IsZero() {
			key.LastUsedAt = &last
		}
		tokens = append(tokens, Token{Key: key, ID: token.ID, Expired: token.HasExpired, Revoked: token.IsRevoked})
	}
	return tokens, nil
}

func (g *grafanaClient) CreateToken(ctx context.Context, id int64, name string) (string, error) {
	resp, err := g.api.ServiceAccounts.CreateToken(service_accounts.NewCreateTokenParamsWithContext(ctx).
		WithServiceAccountID(id).WithBody(&models.AddServiceAccountTokenCommand{Name: name}))
	if err != nil {
		return "", err
	}
	token := resp.GetPayload().Key
	if token == "" {
		return "", withStatus(errGrafanaResponse, resp.Code())
	}
	return token, nil
}

func (g *grafanaClient) DeleteToken(ctx context.Context, id, tokenID int64) error {
	_, err := g.api.ServiceAccounts.DeleteTokenWithParams(service_accounts.NewDeleteTokenParamsWithContext(ctx).
		WithServiceAccountID(id).WithTokenID(tokenID))
	return err
}

func isStatus(err error, code int) bool {
	var status interface{ IsCode(int) bool }
	return errors.As(err, &status) && status.IsCode(code)
}

func roleUID(role string) string {
	digest := sha1.Sum([]byte(role))
	prefix, _, _ := strings.Cut(role, ":")
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(digest[:])
}
