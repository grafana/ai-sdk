// Package grafanafake is an in-memory Grafana for tests: the service account,
// service account token and role assignment endpoints that
// [github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi.Client] calls,
// with the refusals and validations Grafana applies to them.
package grafanafake

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

// KnownRoles are the role names the fake registers, with the UIDs Grafana
// derives from them.
var KnownRoles = []string{
	"fixed:aigateway.ext.grafana.app:aigateway:modelinvoker",
	"plugins:grafana-aigateway-app:coding-agent-access",
	"fixed:aigateway.ext.grafana.app:aigateway:catalogwriter",
	"fixed:dashboards:writer",
}

// Account is a service account in the fake.
type Account struct {
	ID       int64
	Name     string
	OrgID    int64
	Role     string
	Disabled bool
	External bool
	Roles    []string
}

// Token is a service account token in the fake.
type Token struct {
	ID         int64
	AccountID  int64
	Name       string
	Secret     string
	Created    time.Time
	LastUsedAt *time.Time
	Expiration *time.Time
	Revoked    bool
}

// Grafana is the fake. Set its exported fields before the first request.
type Grafana struct {
	// ManagedToken is the bearer token the fake accepts.
	ManagedToken string
	// AccessToken, when set, is the X-Access-Token value the fake accepts.
	AccessToken string
	// OrgID is the organization of the managed account.
	OrgID int64
	// NoRoleAssignment makes the fake behave as Grafana OSS.
	NoRoleAssignment bool
	// DenyRoleStatus makes the status endpoint answer 403 instead of 200.
	DenyRoleStatus bool
	// RefuseRoleChanges makes role assignment answer 403.
	RefuseRoleChanges bool
	// MaxSecondsToLive, when positive, is the longest token life the fake
	// accepts, and a token without a life is refused.
	MaxSecondsToLive int64
	// TokenExpirationDayLimit, when positive, is the instance's token
	// expiration day limit: a token without a life, or with a longer one, is
	// refused with the plain-text body Grafana answers with.
	TokenExpirationDayLimit int
	// Now returns the time; nil means time.Now.
	Now func() time.Time

	mu       sync.Mutex
	accounts map[int64]*Account
	tokens   map[int64]*Token
	nextID   int64
	calls    []string
	server   *httptest.Server
}

// New starts a fake Grafana for the managed token and organization.
func New(t testing.TB, managedToken string, orgID int64) *Grafana {
	t.Helper()
	g := &Grafana{ManagedToken: managedToken, OrgID: orgID, accounts: map[int64]*Account{}, tokens: map[int64]*Token{}, nextID: 100}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/user", g.handle(g.user))
	mux.HandleFunc("GET /api/access-control/status", g.handle(g.status))
	mux.HandleFunc("GET /api/serviceaccounts/search", g.handle(g.search))
	mux.HandleFunc("POST /api/serviceaccounts", g.handle(g.createAccount))
	mux.HandleFunc("GET /api/serviceaccounts/{id}", g.handle(g.getAccount))
	mux.HandleFunc("DELETE /api/serviceaccounts/{id}", g.handle(g.deleteAccount))
	mux.HandleFunc("GET /api/access-control/users/{id}/roles", g.handle(g.getRoles))
	mux.HandleFunc("PUT /api/access-control/users/{id}/roles", g.handle(g.putRoles))
	mux.HandleFunc("GET /api/serviceaccounts/{id}/tokens", g.handle(g.listTokens))
	mux.HandleFunc("POST /api/serviceaccounts/{id}/tokens", g.handle(g.createToken))
	mux.HandleFunc("DELETE /api/serviceaccounts/{id}/tokens/{tokenID}", g.handle(g.deleteToken))
	g.server = httptest.NewServer(mux)
	t.Cleanup(g.server.Close)
	return g
}

// URL is the base URL of the fake.
func (g *Grafana) URL() string { return g.server.URL }

// Calls returns every request the fake answered, as "METHOD path".
func (g *Grafana) Calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.calls)
}

// Accounts returns the fake's service accounts by name.
func (g *Grafana) Accounts() map[string]Account {
	g.mu.Lock()
	defer g.mu.Unlock()
	accounts := map[string]Account{}
	for _, account := range g.accounts {
		copied := *account
		copied.Roles = slices.Clone(account.Roles)
		accounts[account.Name] = copied
	}
	return accounts
}

// Tokens returns the live tokens of the account with this name.
func (g *Grafana) Tokens(name string) []Token {
	g.mu.Lock()
	defer g.mu.Unlock()
	var tokens []Token
	for _, token := range g.tokens {
		if account := g.accounts[token.AccountID]; account != nil && account.Name == name {
			tokens = append(tokens, *token)
		}
	}
	slices.SortFunc(tokens, func(a, b Token) int { return int(a.ID - b.ID) })
	return tokens
}

// Authenticates reports whether the secret is a token the fake would accept,
// as Grafana does for a request that carries it: it exists, is not revoked
// and has not expired, and its account is enabled.
func (g *Grafana) Authenticates(secret string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, token := range g.tokens {
		if token.Secret != secret {
			continue
		}
		account := g.accounts[token.AccountID]
		expired := token.Expiration != nil && !token.Expiration.After(g.now())
		return account != nil && !account.Disabled && !token.Revoked && !expired
	}
	return false
}

// AddAccount adds a service account, for tests that need one an administrator
// made.
func (g *Grafana) AddAccount(account Account) Account {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nextID++
	account.ID = g.nextID
	if account.OrgID == 0 {
		account.OrgID = g.OrgID
	}
	if account.Role == "" {
		account.Role = "None"
	}
	g.accounts[account.ID] = &account
	return account
}

// AddToken adds a token to the account with this name and returns its secret.
func (g *Grafana) AddToken(name string, change func(*Token)) Token {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, account := range g.accounts {
		if account.Name == name {
			return *g.newToken(account.ID, "added-"+strconv.FormatInt(g.nextID+1, 10), 0, change)
		}
	}
	return Token{}
}

func (g *Grafana) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *Grafana) newToken(accountID int64, name string, secondsToLive int64, change func(*Token)) *Token {
	g.nextID++
	var random [12]byte
	_, _ = rand.Read(random[:])
	token := &Token{ID: g.nextID, AccountID: accountID, Name: name, Secret: "glsa_" + hex.EncodeToString(random[:]), Created: g.now()}
	if secondsToLive > 0 {
		expires := token.Created.Add(time.Duration(secondsToLive) * time.Second)
		token.Expiration = &expires
	}
	if change != nil {
		change(token)
	}
	g.tokens[token.ID] = token
	return token
}

type handler func(w http.ResponseWriter, r *http.Request)

func (g *Grafana) handle(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.calls = append(g.calls, r.Method+" "+r.URL.Path)
		g.mu.Unlock()
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		accessToken := r.Header.Get("X-Access-Token")
		managed := g.ManagedToken != "" && bearer == g.ManagedToken
		exchanged := g.AccessToken != "" && accessToken == g.AccessToken
		if !managed && !exchanged {
			respond(w, http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			return
		}
		next(w, r)
	}
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func message(w http.ResponseWriter, status int, text string) {
	respond(w, status, map[string]string{"message": text})
}

func plain(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(text))
}

// login is how Grafana derives a service account's login from its name, which
// must be unique: lowercased, with the first double dash made single.
func login(name string) string {
	return strings.Replace(strings.ToLower(name), "--", "-", 1)
}

func (g *Grafana) user(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, map[string]any{"orgId": g.OrgID, "uid": "service-account:managed"})
}

func (g *Grafana) status(w http.ResponseWriter, _ *http.Request) {
	switch {
	case g.NoRoleAssignment:
		message(w, http.StatusNotFound, "Not found")
	case g.DenyRoleStatus:
		message(w, http.StatusForbidden, "Permissions needed: status:accesscontrol")
	default:
		respond(w, http.StatusOK, map[string]bool{"enabled": true})
	}
}

func accountBody(account *Account) map[string]any {
	return map[string]any{
		"id": account.ID, "name": account.Name, "login": "sa-" + account.Name, "orgId": account.OrgID,
		"role": account.Role, "isDisabled": account.Disabled, "isExternal": account.External,
	}
}

func (g *Grafana) search(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	query := r.URL.Query().Get("query")
	found := []map[string]any{}
	for _, account := range g.accounts {
		if strings.Contains(account.Name, query) {
			found = append(found, accountBody(account))
		}
	}
	respond(w, http.StatusOK, map[string]any{"totalCount": len(found), "serviceAccounts": found, "page": 1, "perPage": 1000})
}

func (g *Grafana) createAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name == "" {
		message(w, http.StatusBadRequest, "Bad request data")
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, account := range g.accounts {
		if login(account.Name) == login(body.Name) {
			message(w, http.StatusConflict, "service account already exists")
			return
		}
	}
	g.nextID++
	account := &Account{ID: g.nextID, Name: body.Name, OrgID: g.OrgID, Role: body.Role}
	g.accounts[account.ID] = account
	respond(w, http.StatusCreated, accountBody(account))
}

func (g *Grafana) account(w http.ResponseWriter, r *http.Request) (*Account, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	account := g.accounts[id]
	if err != nil || account == nil {
		message(w, http.StatusNotFound, "Service account not found")
		return nil, false
	}
	return account, true
}

func (g *Grafana) getAccount(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if account, ok := g.account(w, r); ok {
		respond(w, http.StatusOK, accountBody(account))
	}
}

func (g *Grafana) deleteAccount(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	delete(g.accounts, account.ID)
	for id, token := range g.tokens {
		if token.AccountID == account.ID {
			delete(g.tokens, id)
		}
	}
	message(w, http.StatusOK, "Service account deleted")
}

func (g *Grafana) getRoles(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	roles := []map[string]string{}
	for _, name := range account.Roles {
		roles = append(roles, map[string]string{"uid": grafanaapi.RoleUID(name), "name": name})
	}
	respond(w, http.StatusOK, roles)
}

func (g *Grafana) putRoles(w http.ResponseWriter, r *http.Request) {
	if g.RefuseRoleChanges {
		message(w, http.StatusForbidden, "Permissions needed: users.roles:add")
		return
	}
	var body struct {
		RoleUIDs []string `json:"roleUids"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		message(w, http.StatusBadRequest, "Bad request data")
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	var names []string
	for _, uid := range body.RoleUIDs {
		index := slices.IndexFunc(KnownRoles, func(name string) bool { return grafanaapi.RoleUID(name) == uid })
		if index < 0 {
			message(w, http.StatusNotFound, "Role not found")
			return
		}
		names = append(names, KnownRoles[index])
	}
	account.Roles = names
	message(w, http.StatusOK, "User roles have been updated.")
}

func (g *Grafana) listTokens(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	tokens := []map[string]any{}
	for _, token := range g.tokens {
		if token.AccountID != account.ID {
			continue
		}
		revoked := token.Revoked
		tokens = append(tokens, map[string]any{
			"id": token.ID, "name": token.Name, "created": token.Created, "lastUsedAt": token.LastUsedAt,
			"expiration": token.Expiration, "hasExpired": token.Expiration != nil && !token.Expiration.After(g.now()), "isRevoked": &revoked,
		})
	}
	respond(w, http.StatusOK, tokens)
}

func (g *Grafana) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string `json:"name"`
		SecondsToLive int64  `json:"secondsToLive"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name == "" {
		message(w, http.StatusBadRequest, "Bad request data")
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	if g.MaxSecondsToLive > 0 {
		if body.SecondsToLive == 0 {
			message(w, http.StatusBadRequest, "Number of seconds before expiration should be set")
			return
		}
		if body.SecondsToLive > g.MaxSecondsToLive {
			message(w, http.StatusBadRequest, "Number of seconds before expiration is greater than the global limit")
			return
		}
	}
	if g.TokenExpirationDayLimit > 0 {
		if body.SecondsToLive == 0 {
			plain(w, http.StatusBadRequest, "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set")
			return
		}
		if body.SecondsToLive > int64(g.TokenExpirationDayLimit)*24*3600 {
			plain(w, http.StatusBadRequest, "The expiration date input exceeds the limit for service account access tokens expiration date")
			return
		}
	}
	token := g.newToken(account.ID, body.Name, body.SecondsToLive, nil)
	respond(w, http.StatusOK, map[string]any{"id": token.ID, "name": token.Name, "key": token.Secret})
}

func (g *Grafana) deleteToken(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.account(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("tokenID"), 10, 64)
	token := g.tokens[id]
	if err != nil || token == nil || token.AccountID != account.ID {
		message(w, http.StatusNotFound, "Service account token not found")
		return
	}
	delete(g.tokens, id)
	message(w, http.StatusOK, "Service account token deleted")
}
