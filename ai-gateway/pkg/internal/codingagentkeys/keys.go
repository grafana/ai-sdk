package codingagentkeys

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
)

const (
	basicRoleNone     = "None"
	accountNamePrefix = "coding-agent-"
)

var (
	// ErrPermissionDenied means the issuer cannot serve the requested namespace.
	ErrPermissionDenied = errors.New("coding agent keys: permission denied")
	// ErrAccountUnusable means the account does not meet the operation's requirements.
	ErrAccountUnusable = errors.New("coding agent keys: unusable service account")
	// ErrUnsupported means the environment cannot issue coding-agent keys.
	ErrUnsupported = errors.New("coding agent keys: unsupported")
)

// Issuer resolves the Grafana credentials for an authorized route namespace.
type Issuer func(ctx context.Context, namespace string) (Grafana, error)

// Grafana is the issuer's account, role and token API in one organization.
type Grafana interface {
	GetAccount(context.Context, int64) (Account, error)
	FindAccount(context.Context, string) (Account, error)
	CreateAccount(context.Context, string) (Account, error)
	Roles(context.Context, int64) ([]string, error)
	ListRoleUIDs(context.Context) (map[string]string, error)
	AddRole(context.Context, int64, string) error
	Tokens(context.Context, int64) ([]Token, error)
	CreateToken(context.Context, int64, string) (string, error)
	DeleteToken(context.Context, int64, int64) error
}

// Account is the identity, basic role and status of a Grafana service account.
type Account struct {
	ID, OrgID       int64
	UID, Name, Role string
	Disabled        bool
}

// Key is the public metadata for the current token.
type Key struct {
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// Token is Grafana's token record without the secret.
type Token struct {
	Key
	ID               int64
	Expired, Revoked bool
}

// Service manages a verified user's coding-agent key.
type Service struct {
	issuer Issuer
	roles  [2]string
	logger *slog.Logger
}

// New creates a key service. A nil issuer means key management is unsupported.
func New(issuer Issuer, group, pluginID string, logger *slog.Logger) *Service {
	return &Service{issuer: issuer, logger: logger, roles: [2]string{
		"fixed:" + group + ":aigateway:modelinvoker",
		"plugins:" + pluginID + ":coding-agent-access",
	}}
}

func (s *Service) account(ctx context.Context, namespace, uid string, create bool) (Grafana, Account, error) {
	if s.issuer == nil {
		return nil, Account{}, atStep("resolve_issuer", ErrUnsupported)
	}
	api, err := s.issuer(ctx, namespace)
	if err != nil {
		return nil, Account{}, atStep("resolve_issuer", err)
	}
	name := accountNamePrefix + uid
	account, err := api.FindAccount(ctx, name)
	if err != nil {
		return nil, Account{}, atStep("find_account", err)
	}
	if account.ID == 0 {
		if !create {
			return api, Account{}, nil
		}
		account, err = api.CreateAccount(ctx, name)
		if err != nil {
			return nil, Account{}, atStep("create_account", err)
		}
	}
	if account.ID < 1 || account.Name != name || account.Role != basicRoleNone || (create && account.Disabled) {
		return nil, Account{}, atStep("validate_account", ErrAccountUnusable)
	}
	roles, err := api.Roles(ctx, account.ID)
	if err != nil {
		return nil, Account{}, atStep("list_roles", err)
	}
	for _, role := range roles {
		if !slices.Contains(s.roles[:], role) {
			return nil, Account{}, atStep("validate_roles", ErrAccountUnusable)
		}
	}
	if create {
		if err := s.addMissingRoles(ctx, api, account.ID, roles); err != nil {
			return nil, Account{}, err
		}
	}
	return api, account, nil
}

func (s *Service) addMissingRoles(ctx context.Context, api Grafana, accountID int64, assigned []string) error {
	var available map[string]string
	var missingUIDs [len(s.roles)]string
	for i, role := range s.roles {
		if slices.Contains(assigned, role) {
			continue
		}
		if available == nil {
			var err error
			available, err = api.ListRoleUIDs(ctx)
			if err != nil {
				return atStep("resolve_role_uids", err)
			}
		}
		uid := available[role]
		if uid == "" {
			return atStep("resolve_role_uids", fmt.Errorf("%w: no UID for required role %q", errGrafanaResponse, role))
		}
		missingUIDs[i] = uid
	}
	for i, uid := range missingUIDs {
		if uid != "" {
			if err := api.AddRole(ctx, accountID, uid); err != nil {
				return atStep([2]string{"add_model_invoker_role", "add_app_access_role"}[i], err)
			}
		}
	}
	return nil
}

// View returns the newest unexpired, unrevoked key, or nil if none exists.
func (s *Service) View(ctx context.Context, namespace, uid string) (*Key, error) {
	api, account, err := s.account(ctx, namespace, uid, false)
	if err != nil || account.ID == 0 {
		return nil, err
	}
	tokens, err := api.Tokens(ctx, account.ID)
	if err != nil {
		return nil, atStep("list_tokens", err)
	}
	var newest *Token
	for _, token := range tokens {
		if !token.Expired && !token.Revoked && (newest == nil || token.CreatedAt.After(newest.CreatedAt) ||
			(token.CreatedAt.Equal(newest.CreatedAt) && token.ID > newest.ID)) {
			newest = &token
		}
	}
	if newest == nil {
		return nil, nil
	}
	return &newest.Key, nil
}

// Create revokes prior tokens before issuing a replacement. It returns the secret once.
func (s *Service) Create(ctx context.Context, namespace, uid string) (string, error) {
	api, account, err := s.account(ctx, namespace, uid, true)
	if err != nil {
		return "", err
	}
	if err := deleteTokens(ctx, api, account.ID); err != nil {
		return "", err
	}
	token, err := api.CreateToken(ctx, account.ID, "coding-agent-"+rand.Text())
	if err != nil {
		return "", atStep("create_token", err)
	}
	s.logger.InfoContext(ctx, "coding agent key created", "actor", "user:"+uid, "namespace", namespace, "account", account.Name)
	return token, nil
}

// Revoke deletes all tokens for the caller's key without deleting the account.
func (s *Service) Revoke(ctx context.Context, namespace, uid string) error {
	api, account, err := s.account(ctx, namespace, uid, false)
	if err != nil {
		return err
	}
	if account.ID != 0 {
		if err := deleteTokens(ctx, api, account.ID); err != nil {
			return err
		}
	}
	s.logger.InfoContext(ctx, "coding agent key revoked", "actor", "user:"+uid, "namespace", namespace, "account", accountNamePrefix+uid)
	return nil
}

func deleteTokens(ctx context.Context, api Grafana, accountID int64) error {
	tokens, err := api.Tokens(ctx, accountID)
	if err != nil {
		return atStep("list_tokens", err)
	}
	for _, token := range tokens {
		if err := api.DeleteToken(ctx, accountID, token.ID); err != nil {
			return atStep("delete_token", err)
		}
	}
	return nil
}
