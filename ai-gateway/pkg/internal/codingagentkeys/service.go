package codingagentkeys

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

// Grafana is the part of the Grafana API key issuance uses, per namespace.
type Grafana interface {
	RoleAssignmentAvailable(ctx context.Context, namespace string) (bool, error)
	SearchServiceAccounts(ctx context.Context, namespace, query string) ([]grafanaapi.Account, error)
	CreateServiceAccount(ctx context.Context, namespace, name string) (grafanaapi.Account, error)
	ServiceAccountRoles(ctx context.Context, namespace string, id int64) ([]grafanaapi.Role, error)
	AddServiceAccountRole(ctx context.Context, namespace string, id int64, roleUID string) error
	ListTokens(ctx context.Context, namespace string, id int64) ([]grafanaapi.Token, error)
	CreateToken(ctx context.Context, namespace string, id int64, name string, expiresIn time.Duration) (grafanaapi.NewToken, error)
	DeleteToken(ctx context.Context, namespace string, id, tokenID int64) error
}

var _ Grafana = (*grafanaapi.Client)(nil)

// Config configures a [Service].
type Config struct {
	// Grafana issues the accounts and tokens. Nil means the Gateway has no
	// Grafana credentials, so keys are unsupported.
	Grafana Grafana
	Roles   Roles
	Logger  *slog.Logger
	// Now returns the current time; nil means [time.Now].
	Now func() time.Time
}

// Service issues, lists and revokes a user's own coding-agent keys.
type Service struct {
	grafana Grafana
	roles   Roles
	logger  *slog.Logger
	now     func() time.Time
}

// NewService returns a service. The logger and the roles are required.
func NewService(config Config) (*Service, error) {
	if config.Logger == nil || config.Roles.Invoker == "" || config.Roles.AppAccess == "" {
		return nil, errors.New("codingagentkeys: the logger and roles are required")
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		grafana: config.Grafana, roles: config.Roles, logger: config.Logger, now: now,
	}, nil
}

// Owner is the verified user whose keys an operation touches, and the
// namespace the request names.
type Owner struct {
	Namespace string
	UID       string
}

// Key is a live or expired key; its secret is never part of it.
type Key struct {
	ID         int64
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	Expired    bool
}

// Created is a new key with its secret, which exists only in this value.
type Created struct {
	Key
	Secret         string
	ServiceAccount string
}

// Creation says whether keys can be created and, if not, why.
type Creation struct {
	Available bool           `json:"available"`
	Reason    CreationReason `json:"reason,omitempty"`
}

// CreationReason is why keys cannot be created.
type CreationReason string

const (
	// ReasonNotConfigured means the Gateway has no Grafana credentials for it.
	ReasonNotConfigured CreationReason = "not_configured"
	// ReasonNoRoleAssignment means Grafana cannot assign roles to service accounts.
	ReasonNoRoleAssignment CreationReason = "no_role_assignment"
	// ReasonNamespace means the Gateway's credentials do not serve the namespace.
	ReasonNamespace CreationReason = "namespace_not_served"
)

// Listing is a user's keys and whether more can be created.
type Listing struct {
	Keys     []Key
	Creation Creation
}

// Create issues a new key on the user's account. A zero expiresIn means the
// key does not expire. It creates the service account when the user has none.
// An account stays when a later step fails: requests of the same user share
// it, so no request deletes it, and the next creation checks it and completes
// it. The cap on live keys is checked before the token is created, so
// concurrent creations can exceed it briefly.
func (s *Service) Create(ctx context.Context, owner Owner, expiresIn time.Duration) (created Created, err error) {
	defer func() {
		if err != nil {
			s.logger.WarnContext(ctx, "coding agent key creation failed", "event", "coding_agent_key_create_failed",
				"actor", actorOf(owner), "namespace", owner.Namespace, "class", classify(err).class)
		}
	}()
	if !ValidUserUID(owner.UID) {
		return Created{}, ErrInvalidUser
	}
	if expiresIn != 0 && (expiresIn < day || expiresIn > maxExpiryDays*day || expiresIn%day != 0) {
		return Created{}, ErrInvalidExpiry
	}
	if s.grafana == nil {
		return Created{}, ErrNotConfigured
	}

	available, err := s.grafana.RoleAssignmentAvailable(ctx, owner.Namespace)
	if err != nil {
		return Created{}, err
	}
	if !available {
		return Created{}, ErrNoRoleAssignment
	}
	name := AccountName(owner.UID)
	account, err := s.findOrCreate(ctx, owner.Namespace, name)
	if err != nil {
		return Created{}, err
	}
	if !usable(account, name) {
		return Created{}, ErrAccountUnusable
	}
	if err := s.ensureRoles(ctx, owner.Namespace, account.ID); err != nil {
		return Created{}, err
	}
	tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.ID)
	if err != nil {
		return Created{}, err
	}
	if liveKeys(tokens) >= maxKeys {
		return Created{}, ErrKeyLimit
	}
	token, err := s.grafana.CreateToken(ctx, owner.Namespace, account.ID, s.tokenName(), expiresIn)
	if err != nil {
		return Created{}, err
	}
	createdAt := s.now()
	key := Key{ID: token.ID, CreatedAt: createdAt}
	if expiresIn > 0 {
		expires := createdAt.Add(expiresIn)
		key.ExpiresAt = &expires
	}
	s.logger.InfoContext(ctx, "coding agent key created", "event", "coding_agent_key_created",
		"actor", actorOf(owner), "namespace", owner.Namespace,
		"service_account", name, "service_account_id", account.ID, "token_id", token.ID, "expires", expiresIn > 0)
	return Created{Key: key, Secret: token.Secret, ServiceAccount: name}, nil
}

// List returns the user's own keys, newest first, and whether more can be
// created. Without credentials, a role assignment API or a served namespace
// there are no keys, and the listing says why creation is unavailable.
func (s *Service) List(ctx context.Context, owner Owner) (Listing, error) {
	if !ValidUserUID(owner.UID) {
		return Listing{}, ErrInvalidUser
	}
	if s.grafana == nil {
		return Listing{Creation: Creation{Reason: ReasonNotConfigured}}, nil
	}
	available, err := s.grafana.RoleAssignmentAvailable(ctx, owner.Namespace)
	switch {
	case errors.Is(err, grafanaapi.ErrNamespace):
		return Listing{Creation: Creation{Reason: ReasonNamespace}}, nil
	case err != nil:
		return Listing{}, err
	case !available:
		return Listing{Creation: Creation{Reason: ReasonNoRoleAssignment}}, nil
	}
	listing := Listing{Keys: []Key{}, Creation: Creation{Available: true}}
	account, found, err := s.findAccount(ctx, owner.Namespace, AccountName(owner.UID))
	if err != nil {
		return Listing{}, err
	}
	if !found {
		return listing, nil
	}
	tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.ID)
	if err != nil {
		return Listing{}, err
	}
	for _, token := range tokens {
		if token.Revoked {
			continue
		}
		listing.Keys = append(listing.Keys, Key{
			ID: token.ID, CreatedAt: token.Created, LastUsedAt: token.LastUsedAt,
			ExpiresAt: token.Expiration, Expired: token.Expired,
		})
	}
	sort.SliceStable(listing.Keys, func(i, j int) bool { return listing.Keys[i].CreatedAt.After(listing.Keys[j].CreatedAt) })
	return listing, nil
}

// Revoke deletes one of the user's own keys. A key ID that is not among the
// tokens of the user's own account is [ErrKeyNotFound], whoever owns it.
func (s *Service) Revoke(ctx context.Context, owner Owner, tokenID int64) (err error) {
	defer func() {
		if err != nil {
			s.logger.WarnContext(ctx, "coding agent key revocation failed", "event", "coding_agent_key_revoke_failed",
				"actor", actorOf(owner), "namespace", owner.Namespace, "token_id", tokenID, "class", classify(err).class)
		}
	}()
	if !ValidUserUID(owner.UID) {
		return ErrInvalidUser
	}
	if s.grafana == nil {
		return ErrNotConfigured
	}
	account, found, err := s.findAccount(ctx, owner.Namespace, AccountName(owner.UID))
	if err != nil {
		return err
	}
	if !found {
		return ErrKeyNotFound
	}
	tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(tokens, func(token grafanaapi.Token) bool { return token.ID == tokenID }) {
		return ErrKeyNotFound
	}
	if err := s.grafana.DeleteToken(ctx, owner.Namespace, account.ID, tokenID); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "coding agent key revoked", "event", "coding_agent_key_revoked",
		"actor", actorOf(owner), "namespace", owner.Namespace,
		"service_account", account.Name, "service_account_id", account.ID, "token_id", tokenID)
	return nil
}

// findAccount returns the account named exactly name. Grafana's search matches
// a substring, so the result is filtered by exact name.
func (s *Service) findAccount(ctx context.Context, namespace, name string) (grafanaapi.Account, bool, error) {
	accounts, err := s.grafana.SearchServiceAccounts(ctx, namespace, name)
	if err != nil {
		return grafanaapi.Account{}, false, err
	}
	for _, account := range accounts {
		if account.Name == name {
			return account, true, nil
		}
	}
	return grafanaapi.Account{}, false, nil
}

// findOrCreate returns the account named name, creating it when it does not
// exist. When Grafana refuses the name because an account with that login
// exists, as when a concurrent request just created it, the account is looked up
// again; the caller applies the same checks to it as to any account it finds.
// If the lookup finds no account of that name, another account has the login,
// and this one cannot be used.
func (s *Service) findOrCreate(ctx context.Context, namespace, name string) (grafanaapi.Account, error) {
	account, found, err := s.findAccount(ctx, namespace, name)
	if err != nil || found {
		return account, err
	}
	account, err = s.grafana.CreateServiceAccount(ctx, namespace, name)
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, grafanaapi.ErrAlreadyExists) {
		return grafanaapi.Account{}, err
	}
	account, found, err = s.findAccount(ctx, namespace, name)
	switch {
	case err != nil:
		return grafanaapi.Account{}, err
	case !found:
		return grafanaapi.Account{}, ErrAccountUnusable
	}
	return account, nil
}

// ensureRoles gives the account the two expected roles it lacks, one at a time.
// It never removes a role: an account that holds any other directly assigned
// role is [ErrAccountUnusable], and is left as it is. When adding a role fails
// because a concurrent request of the user added it first, the role is there.
func (s *Service) ensureRoles(ctx context.Context, namespace string, id int64) error {
	held, err := s.heldRoles(ctx, namespace, id)
	if err != nil {
		return err
	}
	names, uids := s.roles.Names(), s.roles.UIDs()
	for i, name := range names {
		if slices.Contains(held, name) {
			continue
		}
		if addErr := s.grafana.AddServiceAccountRole(ctx, namespace, id, uids[i]); addErr != nil {
			again, readErr := s.heldRoles(ctx, namespace, id)
			switch {
			case errors.Is(readErr, ErrAccountUnusable):
				return readErr
			case readErr != nil || !slices.Contains(again, name):
				return addErr
			}
		}
	}
	return nil
}

// heldRoles returns the names of the account's directly assigned roles, or
// [ErrAccountUnusable] when any of them is not one of the expected two.
func (s *Service) heldRoles(ctx context.Context, namespace string, id int64) ([]string, error) {
	roles, err := s.grafana.ServiceAccountRoles(ctx, namespace, id)
	if err != nil {
		return nil, err
	}
	names := roleNames(roles)
	expected := s.roles.Names()
	if slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(expected, name) }) {
		return nil, ErrAccountUnusable
	}
	return names, nil
}

// usable reports whether an account has the derived name, the basic role None,
// and is enabled and not managed for an app. The Gateway checks it on the
// account it found or created, before it changes the account's roles, so an
// account that fails is left as it is.
func usable(account grafanaapi.Account, name string) bool {
	return account.Name == name && account.Role == basicRoleNone && !account.Disabled && !account.External
}

const basicRoleNone = "None"

func roleNames(roles []grafanaapi.Role) []string {
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = role.Name
	}
	slices.Sort(names)
	return names
}

func liveKeys(tokens []grafanaapi.Token) int {
	live := 0
	for _, token := range tokens {
		if !token.Expired && !token.Revoked {
			live++
		}
	}
	return live
}

func (s *Service) tokenName() string {
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	return "key-" + s.now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(suffix[:])
}

func actorOf(owner Owner) string { return "user:" + owner.UID }
