package codingagentkeys

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
)

// Errors a caller can act on. Every other error is a failure of Grafana.
var (
	// ErrUnsupported reports that keys cannot be issued: the Gateway has no
	// Grafana credentials for them, or Grafana has no role assignment API.
	ErrUnsupported = errors.New("codingagentkeys: key issuance is unsupported")
	// ErrNotConfigured is [ErrUnsupported] without Grafana credentials.
	ErrNotConfigured = fmt.Errorf("%w: the Gateway has no Grafana credentials for it", ErrUnsupported)
	// ErrNoRoleAssignment is [ErrUnsupported] on a Grafana without the role
	// assignment API, such as Grafana OSS.
	ErrNoRoleAssignment = fmt.Errorf("%w: this Grafana cannot assign roles to service accounts", ErrUnsupported)
	// ErrInvalidUser reports a user UID Grafana cannot have issued.
	ErrInvalidUser = errors.New("codingagentkeys: the user UID is invalid")
	// ErrInvalidAgent reports an agent outside the closed set.
	ErrInvalidAgent = errors.New("codingagentkeys: unknown coding agent")
	// ErrInvalidExpiry reports an expiry outside the allowed range.
	ErrInvalidExpiry = errors.New("codingagentkeys: invalid expiry")
	// ErrKeyLimit reports that the user has the most live keys for the agent.
	ErrKeyLimit = errors.New("codingagentkeys: too many live keys for the agent")
	// ErrKeyNotFound reports that the user has no such key.
	ErrKeyNotFound = errors.New("codingagentkeys: key not found")
	// ErrAccountUnusable reports a service account that cannot be used for
	// keys: one that fails verification, for example because an administrator
	// changed its basic role or disabled it, or one whose name Grafana
	// refuses because another account has the same login.
	ErrAccountUnusable = errors.New("codingagentkeys: the service account for the agent cannot be used")
)

// RateLimitedError reports that the user created too many keys recently.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return "codingagentkeys: too many key creations; retry after " + e.RetryAfter.Round(time.Second).String()
}

// ExpiryRefusedError reports that Grafana refused the token's expiry, for
// example because the instance limits token lifetimes. Message is Grafana's.
type ExpiryRefusedError struct {
	Message string
}

func (e *ExpiryRefusedError) Error() string {
	return "codingagentkeys: Grafana refused the expiry: " + e.Message
}

// Grafana is the part of the Grafana API key issuance uses, per namespace.
type Grafana interface {
	RoleAssignmentAvailable(ctx context.Context, namespace string) (bool, error)
	SearchServiceAccounts(ctx context.Context, namespace, query string) ([]grafanaapi.Account, error)
	GetServiceAccount(ctx context.Context, namespace string, id int64) (grafanaapi.Account, error)
	CreateServiceAccount(ctx context.Context, namespace, name string) (grafanaapi.Account, error)
	DeleteServiceAccount(ctx context.Context, namespace string, id int64) error
	ServiceAccountRoles(ctx context.Context, namespace string, id int64) ([]grafanaapi.Role, error)
	SetServiceAccountRoles(ctx context.Context, namespace string, id int64, roleUIDs []string) error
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
	Limits  Limits
	Logger  *slog.Logger
	// Now returns the current time; nil means [time.Now].
	Now func() time.Time
}

// Service issues, lists and revokes a user's own coding-agent keys.
type Service struct {
	grafana Grafana
	roles   Roles
	limits  Limits
	logger  *slog.Logger
	now     func() time.Time
	limiter *creationLimiter
	locks   keyedMutex
}

// NewService returns a service. Every field of the configuration but Grafana
// and Now is required.
func NewService(config Config) (*Service, error) {
	if config.Logger == nil || config.Roles.Invoker == "" || config.Roles.AppAccess == "" ||
		config.Limits.MaxKeysPerAgent < 1 || config.Limits.MaxCreationsPerWindow < 1 ||
		config.Limits.CreationWindow <= 0 || config.Limits.MaxExpiry < day {
		return nil, errors.New("codingagentkeys: the logger, roles and limits are required")
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		grafana: config.Grafana, roles: config.Roles, limits: config.Limits, logger: config.Logger, now: now,
		limiter: newCreationLimiter(config.Limits, now),
	}, nil
}

// Limits returns the limits the service applies.
func (s *Service) Limits() Limits { return s.limits }

// Owner is the verified user whose keys an operation touches, and the
// namespace the request names.
type Owner struct {
	Namespace string
	UID       string
}

// Key is a live or expired key; its secret is never part of it.
type Key struct {
	ID         int64
	Agent      Agent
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

// Create issues a new key for the user's account for agent. A zero expiresIn
// means the key does not expire. It creates the service account when the user
// has none, and removes an account it created when a later step fails.
func (s *Service) Create(ctx context.Context, owner Owner, agent Agent, expiresIn time.Duration) (created Created, err error) {
	defer func() {
		if err != nil {
			s.logger.WarnContext(ctx, "coding agent key creation failed", "event", "coding_agent_key_create_failed",
				"actor", actorOf(owner), "namespace", owner.Namespace, "agent", string(agent), "class", failureClass(err))
		}
	}()
	if !ValidUserUID(owner.UID) {
		return Created{}, ErrInvalidUser
	}
	if !slices.Contains(Agents(), agent) {
		return Created{}, ErrInvalidAgent
	}
	if expiresIn != 0 && (expiresIn < day || expiresIn > s.limits.MaxExpiry || expiresIn%day != 0) {
		return Created{}, ErrInvalidExpiry
	}
	if s.grafana == nil {
		return Created{}, ErrNotConfigured
	}
	if allowed, retry := s.limiter.allow(owner.Namespace + "/" + owner.UID); !allowed {
		return Created{}, &RateLimitedError{RetryAfter: retry}
	}
	unlock := s.locks.lock(owner.Namespace + "/" + owner.UID + "/" + string(agent))
	defer unlock()

	available, err := s.grafana.RoleAssignmentAvailable(ctx, owner.Namespace)
	if err != nil {
		return Created{}, err
	}
	if !available {
		return Created{}, ErrNoRoleAssignment
	}
	name := AccountName(agent, owner.UID)
	account, newAccount, err := s.findOrCreate(ctx, owner.Namespace, name)
	if err != nil {
		return Created{}, err
	}
	defer func() {
		if err != nil && newAccount {
			s.removeAccount(ctx, owner.Namespace, account.ID)
		}
	}()
	if !newAccount && !usable(account, name) {
		return Created{}, ErrAccountUnusable
	}
	if err := s.ensureRoles(ctx, owner.Namespace, account.ID); err != nil {
		return Created{}, err
	}
	if err := s.verify(ctx, owner.Namespace, account.ID, name); err != nil {
		return Created{}, err
	}
	tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.ID)
	if err != nil {
		return Created{}, err
	}
	if liveKeys(tokens) >= s.limits.MaxKeysPerAgent {
		return Created{}, ErrKeyLimit
	}
	token, err := s.grafana.CreateToken(ctx, owner.Namespace, account.ID, s.tokenName(), expiresIn)
	if err != nil {
		return Created{}, classifyToken(err)
	}
	createdAt := s.now()
	key := Key{ID: token.ID, Agent: agent, CreatedAt: createdAt}
	if expiresIn > 0 {
		expires := createdAt.Add(expiresIn)
		key.ExpiresAt = &expires
	}
	s.logger.InfoContext(ctx, "coding agent key created", "event", "coding_agent_key_created",
		"actor", actorOf(owner), "namespace", owner.Namespace, "agent", string(agent),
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
	owned, err := s.ownedAccounts(ctx, owner)
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Keys: []Key{}, Creation: Creation{Available: true}}
	for _, account := range owned {
		tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.account.ID)
		if err != nil {
			return Listing{}, err
		}
		for _, token := range tokens {
			if token.Revoked {
				continue
			}
			listing.Keys = append(listing.Keys, Key{
				ID: token.ID, Agent: account.agent, CreatedAt: token.Created, LastUsedAt: token.LastUsedAt,
				ExpiresAt: token.Expiration, Expired: token.Expired,
			})
		}
	}
	sort.SliceStable(listing.Keys, func(i, j int) bool { return listing.Keys[i].CreatedAt.After(listing.Keys[j].CreatedAt) })
	return listing, nil
}

// Revoke deletes one of the user's own keys. A key ID that is not under the
// user's own accounts is [ErrKeyNotFound], whoever owns it.
func (s *Service) Revoke(ctx context.Context, owner Owner, tokenID int64) (err error) {
	defer func() {
		if err != nil {
			s.logger.WarnContext(ctx, "coding agent key revocation failed", "event", "coding_agent_key_revoke_failed",
				"actor", actorOf(owner), "namespace", owner.Namespace, "token_id", tokenID, "class", failureClass(err))
		}
	}()
	if !ValidUserUID(owner.UID) {
		return ErrInvalidUser
	}
	if s.grafana == nil {
		return ErrNotConfigured
	}
	owned, err := s.ownedAccounts(ctx, owner)
	if err != nil {
		return err
	}
	for _, account := range owned {
		tokens, err := s.grafana.ListTokens(ctx, owner.Namespace, account.account.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(tokens, func(token grafanaapi.Token) bool { return token.ID == tokenID }) {
			continue
		}
		if err := s.grafana.DeleteToken(ctx, owner.Namespace, account.account.ID, tokenID); err != nil {
			return err
		}
		s.logger.InfoContext(ctx, "coding agent key revoked", "event", "coding_agent_key_revoked",
			"actor", actorOf(owner), "namespace", owner.Namespace, "agent", string(account.agent),
			"service_account", account.account.Name, "service_account_id", account.account.ID, "token_id", tokenID)
		return nil
	}
	return ErrKeyNotFound
}

type ownedAccount struct {
	agent   Agent
	account grafanaapi.Account
}

// ownedAccounts finds the user's service accounts: for each agent, the
// account whose name is exactly the derived name.
func (s *Service) ownedAccounts(ctx context.Context, owner Owner) ([]ownedAccount, error) {
	var owned []ownedAccount
	for _, agent := range Agents() {
		account, found, err := s.findAccount(ctx, owner.Namespace, AccountName(agent, owner.UID))
		if err != nil {
			return nil, err
		}
		if found {
			owned = append(owned, ownedAccount{agent: agent, account: account})
		}
	}
	return owned, nil
}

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
// exist. An account another Gateway process created between the search and the
// creation is found by a second search. When Grafana refuses the name because
// another account has the same login, the account cannot be used.
func (s *Service) findOrCreate(ctx context.Context, namespace, name string) (account grafanaapi.Account, created bool, err error) {
	account, found, err := s.findAccount(ctx, namespace, name)
	if err != nil || found {
		return account, false, err
	}
	account, err = s.grafana.CreateServiceAccount(ctx, namespace, name)
	if err == nil {
		return account, true, nil
	}
	again, found, searchErr := s.findAccount(ctx, namespace, name)
	switch {
	case searchErr != nil:
		return grafanaapi.Account{}, false, searchErr
	case found:
		return again, false, nil
	case refusedAsExisting(err):
		return grafanaapi.Account{}, false, ErrAccountUnusable
	}
	return grafanaapi.Account{}, false, err
}

// refusedAsExisting reports whether Grafana refused to create an account
// because one with the same login exists. It answers 400 with that message;
// a 409 means the same.
func refusedAsExisting(err error) bool {
	var status *grafanaapi.StatusError
	if !errors.As(err, &status) {
		return false
	}
	return status.Status == http.StatusConflict || (status.Status == http.StatusBadRequest && strings.Contains(status.Message, "already exists"))
}

// ensureRoles sets the account's roles to exactly the expected two when they
// differ.
func (s *Service) ensureRoles(ctx context.Context, namespace string, id int64) error {
	current, err := s.grafana.ServiceAccountRoles(ctx, namespace, id)
	if err != nil {
		return err
	}
	if slices.Equal(roleNames(current), s.roles.Names()) {
		return nil
	}
	return s.grafana.SetServiceAccountRoles(ctx, namespace, id, s.roles.UIDs())
}

// verify checks the account just before a token is created: exactly the
// derived name, the basic role None, enabled, not managed for an app, and
// exactly the two roles.
func (s *Service) verify(ctx context.Context, namespace string, id int64, name string) error {
	account, err := s.grafana.GetServiceAccount(ctx, namespace, id)
	if err != nil {
		return err
	}
	roles, err := s.grafana.ServiceAccountRoles(ctx, namespace, id)
	if err != nil {
		return err
	}
	if account.ID != id || !usable(account, name) || !slices.Equal(roleNames(roles), s.roles.Names()) {
		return ErrAccountUnusable
	}
	return nil
}

// usable reports whether an account has the derived name, the basic role None,
// and is enabled and not managed for an app. The Gateway checks it before it
// changes the account's roles, so an account that fails is left as it is.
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

const cleanupTimeout = 10 * time.Second

// removeAccount deletes an account this call created, after the request's own
// context may have ended.
func (s *Service) removeAccount(ctx context.Context, namespace string, id int64) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if err := s.grafana.DeleteServiceAccount(cleanup, namespace, id); err != nil {
		s.logger.WarnContext(ctx, "coding agent service account cleanup failed", "event", "coding_agent_key_cleanup_failed",
			"namespace", namespace, "service_account_id", id, "class", failureClass(err))
	}
}

func (s *Service) tokenName() string {
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	return "key-" + s.now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(suffix[:])
}

func actorOf(owner Owner) string { return "user:" + owner.UID }

// classifyToken maps Grafana's 400 on a token request that names the token's
// expiration, which is its refusal of the expiry, to [ExpiryRefusedError].
func classifyToken(err error) error {
	var status *grafanaapi.StatusError
	if errors.As(err, &status) && status.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(status.Message), "expiration") {
		return &ExpiryRefusedError{Message: status.Message}
	}
	return err
}

// failureClass names a failure without any of its detail, for logs.
func failureClass(err error) string {
	var rate *RateLimitedError
	var expiry *ExpiryRefusedError
	var status *grafanaapi.StatusError
	switch {
	case errors.Is(err, ErrUnsupported):
		return "unsupported"
	case errors.Is(err, grafanaapi.ErrNamespace):
		return "namespace"
	case errors.Is(err, ErrInvalidUser), errors.Is(err, ErrInvalidAgent), errors.Is(err, ErrInvalidExpiry):
		return "invalid"
	case errors.Is(err, ErrKeyLimit):
		return "key_limit"
	case errors.Is(err, ErrKeyNotFound):
		return "not_found"
	case errors.Is(err, ErrAccountUnusable):
		return "account_unusable"
	case errors.As(err, &rate):
		return "rate_limited"
	case errors.As(err, &expiry):
		return "expiry_refused"
	case errors.As(err, &status):
		return "grafana_" + strconv.Itoa(status.Status)
	default:
		return "grafana_unavailable"
	}
}
