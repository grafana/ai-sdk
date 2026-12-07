package codingagentkeys

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi/grafanafake"
)

const (
	testPluginID     = "grafana-aigateway-app"
	testGroup        = "aigateway.ext.grafana.app"
	testManagedToken = "managed-token-for-tests"
	testNamespace    = "default"
)

type testEnv struct {
	fake    *grafanafake.Grafana
	service *Service
	logs    *bytes.Buffer
	clock   *testClock
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestEnv(t *testing.T, configure func(*grafanafake.Grafana, *Config)) *testEnv {
	t.Helper()
	clock := &testClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	fake := grafanafake.New(t, testManagedToken, 1)
	fake.Now = clock.Now
	logs := &bytes.Buffer{}
	config := Config{Roles: NewRoles(testPluginID, testGroup), Limits: DefaultLimits, Logger: slog.New(slog.NewJSONHandler(&lockedWriter{w: logs}, nil)), Now: clock.Now}
	if configure != nil {
		configure(fake, &config)
	}
	if config.Grafana == nil {
		config.Grafana = newTestClient(t, fake)
	}
	service, err := NewService(config)
	require.NoError(t, err)
	return &testEnv{fake: fake, service: service, logs: logs, clock: clock}
}

func newTestClient(t *testing.T, fake *grafanafake.Grafana) *grafanaapi.Client {
	t.Helper()
	credentials, err := grafanaapi.NewManagedAccount(fake.URL(), testManagedToken)
	require.NoError(t, err)
	client, err := grafanaapi.NewClient(fake.URL(), nil, credentials)
	require.NoError(t, err)
	return client
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func owner(uid string) Owner { return Owner{Namespace: testNamespace, UID: uid} }

func wantRoles() []string { return NewRoles(testPluginID, testGroup).Names() }

func TestService_Create_IssuesAKeyOnTheUsersOwnAccount(t *testing.T) {
	env := newTestEnv(t, nil)
	created, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
	require.NoError(t, err)

	assert.Equal(t, "coding-agent-claude-code-u1", created.ServiceAccount)
	assert.Equal(t, AgentClaudeCode, created.Agent)
	assert.Nil(t, created.ExpiresAt)
	require.NotEmpty(t, created.Secret)
	accounts := env.fake.Accounts()
	require.Len(t, accounts, 1)
	account := accounts["coding-agent-claude-code-u1"]
	assert.Equal(t, "None", account.Role, "no basic role")
	assert.ElementsMatch(t, wantRoles(), account.Roles, "exactly the invoker role and the Gateway-only app access role")
	assert.False(t, account.Disabled)
	tokens := env.fake.Tokens(account.Name)
	require.Len(t, tokens, 1)
	assert.Equal(t, created.ID, tokens[0].ID)
	assert.True(t, env.fake.Authenticates(created.Secret))

	again, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
	require.NoError(t, err)
	assert.NotEqual(t, created.ID, again.ID)
	assert.Len(t, env.fake.Accounts(), 1, "one account per user and agent")
	assert.Len(t, env.fake.Tokens(account.Name), 2)

	_, err = env.service.Create(t.Context(), owner("u1"), AgentPi, 0)
	require.NoError(t, err)
	assert.Len(t, env.fake.Accounts(), 2, "another agent has its own account")
}

func TestService_Create_RefusesInvalidRequestsBeforeCallingGrafana(t *testing.T) {
	maxDays := DefaultLimits.MaxExpiryDays()
	for _, tc := range []struct {
		name      string
		uid       string
		agent     Agent
		expiresIn time.Duration
		want      error
	}{
		{name: "empty user", uid: "", agent: AgentPi, want: ErrInvalidUser},
		{name: "user with a separator", uid: "u1/../admin", agent: AgentPi, want: ErrInvalidUser},
		{name: "user with a space", uid: "u 1", agent: AgentPi, want: ErrInvalidUser},
		{name: "user too long", uid: strings.Repeat("a", 41), agent: AgentPi, want: ErrInvalidUser},
		{name: "unknown agent", uid: "u1", agent: "copilot", want: ErrInvalidAgent},
		{name: "agent with a prefix of a known agent", uid: "u1", agent: "claude", want: ErrInvalidAgent},
		{name: "agent in another case", uid: "u1", agent: "Claude-Code", want: ErrInvalidAgent},
		{name: "less than a day", uid: "u1", agent: AgentPi, expiresIn: 12 * time.Hour, want: ErrInvalidExpiry},
		{name: "not whole days", uid: "u1", agent: AgentPi, expiresIn: 36 * time.Hour, want: ErrInvalidExpiry},
		{name: "negative", uid: "u1", agent: AgentPi, expiresIn: -day, want: ErrInvalidExpiry},
		{name: "past the maximum", uid: "u1", agent: AgentPi, expiresIn: time.Duration(maxDays+1) * day, want: ErrInvalidExpiry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			_, err := env.service.Create(t.Context(), owner(tc.uid), tc.agent, tc.expiresIn)
			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, env.fake.Calls(), "nothing reaches Grafana")
		})
	}
	t.Run("the maximum is allowed", func(t *testing.T) {
		env := newTestEnv(t, nil)
		created, err := env.service.Create(t.Context(), owner("u1"), AgentPi, time.Duration(maxDays)*day)
		require.NoError(t, err)
		require.NotNil(t, created.ExpiresAt)
		assert.Equal(t, env.clock.Now().Add(DefaultLimits.MaxExpiry), *created.ExpiresAt)
		tokens := env.fake.Tokens("coding-agent-pi-u1")
		require.Len(t, tokens, 1)
		require.NotNil(t, tokens[0].Expiration)
		assert.Equal(t, *created.ExpiresAt, *tokens[0].Expiration)
	})
}

func TestService_Create_VerifiesTheAccountBeforeCreatingAToken(t *testing.T) {
	name := AccountName(AgentClaudeCode, "u1")
	for _, tc := range []struct {
		name    string
		account grafanafake.Account
		refused bool
		fixed   bool
	}{
		{name: "an Editor basic role", account: grafanafake.Account{Name: name, Role: "Editor", Roles: wantRoles()}, refused: true},
		{name: "a Viewer basic role", account: grafanafake.Account{Name: name, Role: "Viewer", Roles: wantRoles()}, refused: true},
		{name: "an Admin basic role", account: grafanafake.Account{Name: name, Role: "Admin", Roles: wantRoles()}, refused: true},
		{name: "disabled", account: grafanafake.Account{Name: name, Disabled: true, Roles: wantRoles()}, refused: true},
		{name: "managed for an app", account: grafanafake.Account{Name: name, External: true, Roles: wantRoles()}, refused: true},
		{name: "an extra role is removed", account: grafanafake.Account{Name: name, Roles: append(wantRoles(), "fixed:dashboards:writer")}, fixed: true},
		{name: "only the invoker role is completed", account: grafanafake.Account{Name: name, Roles: []string{wantRoles()[0]}}, fixed: true},
		{name: "no roles are completed", account: grafanafake.Account{Name: name}, fixed: true},
		{name: "the right roles", account: grafanafake.Account{Name: name, Roles: wantRoles()}, fixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			seeded := env.fake.AddAccount(tc.account)
			created, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
			if tc.refused {
				require.ErrorIs(t, err, ErrAccountUnusable)
				assert.Empty(t, env.fake.Tokens(name), "no token is created for an account that fails verification")
				assert.Contains(t, env.fake.Accounts(), name, "the administrator's account is left alone")
				assert.Equal(t, seeded.Role, env.fake.Accounts()[name].Role)
				return
			}
			require.NoError(t, err)
			account := env.fake.Accounts()[name]
			assert.Equal(t, seeded.ID, account.ID, "the existing account is reused")
			assert.Equal(t, "None", account.Role)
			assert.ElementsMatch(t, wantRoles(), account.Roles)
			assert.True(t, env.fake.Authenticates(created.Secret))
		})
	}
}

func TestService_Create_LeavesARefusedAccountAsItIs(t *testing.T) {
	name := AccountName(AgentClaudeCode, "u1")
	extra := []string{"fixed:dashboards:writer"}
	for _, tc := range []struct {
		name    string
		account grafanafake.Account
	}{
		{name: "an Editor basic role", account: grafanafake.Account{Name: name, Role: "Editor", Roles: extra}},
		{name: "disabled", account: grafanafake.Account{Name: name, Disabled: true, Roles: extra}},
		{name: "managed for an app", account: grafanafake.Account{Name: name, External: true, Roles: extra}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			env.fake.AddAccount(tc.account)
			_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
			require.ErrorIs(t, err, ErrAccountUnusable)
			assert.Equal(t, extra, env.fake.Accounts()[name].Roles, "the roles are not rewritten")
			assert.NotContains(t, strings.Join(env.fake.Calls(), " "), "PUT", "no role assignment is attempted")
			assert.Empty(t, env.fake.Tokens(name))
		})
	}
}

func TestService_Create_RefusesAUserWhoseAccountNameConflicts(t *testing.T) {
	env := newTestEnv(t, nil)
	_, err := env.service.Create(t.Context(), owner("alice"), AgentPi, 0)
	require.NoError(t, err)
	_, err = env.service.Create(t.Context(), owner("Alice"), AgentPi, 0)
	require.ErrorIs(t, err, ErrAccountUnusable, "Grafana lowercases the login, so another user's account has it")
	assert.Len(t, env.fake.Accounts(), 1)
	assert.Len(t, env.fake.Tokens("coding-agent-pi-alice"), 1)
	assert.Empty(t, env.fake.Tokens("coding-agent-pi-Alice"))
}

func TestRefusedAsExisting(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "Grafana's refusal of a login that exists", err: &grafanaapi.StatusError{Status: 400, Message: "service account already exists"}, want: true},
		{name: "a conflict", err: &grafanaapi.StatusError{Status: 409}, want: true},
		{name: "another bad request", err: &grafanaapi.StatusError{Status: 400, Message: "Bad request data"}},
		{name: "a bad request without a message", err: &grafanaapi.StatusError{Status: 400}},
		{name: "a server error that says it", err: &grafanaapi.StatusError{Status: 500, Message: "already exists"}},
		{name: "not a status", err: assert.AnError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, refusedAsExisting(tc.err))
		})
	}
}

func TestService_Create_NeverTouchesAnotherUsersAccount(t *testing.T) {
	env := newTestEnv(t, nil)
	other := env.fake.AddAccount(grafanafake.Account{Name: AccountName(AgentClaudeCode, "u12"), Roles: wantRoles()})
	admin := env.fake.AddAccount(grafanafake.Account{Name: "ops-bot", Role: "Admin"})

	created, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
	require.NoError(t, err)
	assert.Equal(t, "coding-agent-claude-code-u1", created.ServiceAccount)
	assert.Empty(t, env.fake.Tokens(other.Name), "u12 shares the prefix u1 but is another user")
	assert.Empty(t, env.fake.Tokens(admin.Name))
}

func TestService_Create_CleansUpAnAccountItCreatedWhenAStepFails(t *testing.T) {
	t.Run("role assignment refused", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		var status *grafanaapi.StatusError
		require.ErrorAs(t, err, &status)
		assert.Equal(t, 403, status.Status)
		assert.Empty(t, env.fake.Accounts(), "the account this call created is removed")
	})
	t.Run("an existing account is kept", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
		env.fake.AddAccount(grafanafake.Account{Name: AccountName(AgentClaudeCode, "u1"), Roles: []string{"fixed:dashboards:writer"}})
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.Error(t, err)
		assert.Len(t, env.fake.Accounts(), 1, "an account this call did not create is not deleted")
		assert.Empty(t, env.fake.Tokens(AccountName(AgentClaudeCode, "u1")))
	})
	t.Run("the instance refuses the expiry", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.MaxSecondsToLive = int64(7 * 24 * 3600) })
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		var refused *ExpiryRefusedError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, "Number of seconds before expiration should be set", refused.Message)
		assert.Empty(t, env.fake.Accounts(), "a new account left without a key is removed")
	})
}

func TestService_Create_SurfacesTheDayLimitRefusalAndOnlyExpiryRefusals(t *testing.T) {
	env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.TokenExpirationDayLimit = 30 })
	_, err := env.service.Create(t.Context(), owner("u1"), AgentPi, 0)
	var refused *ExpiryRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set", refused.Message)
	_, err = env.service.Create(t.Context(), owner("u1"), AgentPi, 90*day)
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "The expiration date input exceeds the limit for service account access tokens expiration date", refused.Message)
	_, err = env.service.Create(t.Context(), owner("u1"), AgentPi, 30*day)
	require.NoError(t, err)

	t.Run("another 400 is not an expiry refusal", func(t *testing.T) {
		assert.NotErrorAs(t, classifyToken(&grafanaapi.StatusError{Status: 400, Message: "Bad request data"}), &refused)
		assert.NotErrorAs(t, classifyToken(&grafanaapi.StatusError{Status: 500, Message: "expiration"}), &refused)
		assert.NotErrorAs(t, classifyToken(&grafanaapi.StatusError{Status: 400}), &refused)
	})
}

func TestService_Create_SurfacesTheInstanceExpiryLimit(t *testing.T) {
	env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.MaxSecondsToLive = int64(7 * 24 * 3600) })
	_, err := env.service.Create(t.Context(), owner("u1"), AgentPi, 30*day)
	var refused *ExpiryRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "Number of seconds before expiration is greater than the global limit", refused.Message)

	created, err := env.service.Create(t.Context(), owner("u1"), AgentPi, 7*day)
	require.NoError(t, err)
	assert.True(t, env.fake.Authenticates(created.Secret))
}

func TestService_Create_IsUnsupportedWithoutRoleAssignmentAndCreatesNothing(t *testing.T) {
	t.Run("Grafana OSS", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.NoRoleAssignment = true })
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.ErrorIs(t, err, ErrNoRoleAssignment)
		require.ErrorIs(t, err, ErrUnsupported)
		assert.Empty(t, env.fake.Accounts())
		assert.Equal(t, []string{"GET /api/user", "GET /api/access-control/status"}, env.fake.Calls(), "only the capability probe reaches Grafana")
	})
	t.Run("no Grafana credentials", func(t *testing.T) {
		service, err := NewService(Config{Roles: NewRoles(testPluginID, testGroup), Limits: DefaultLimits, Logger: slog.New(slog.DiscardHandler)})
		require.NoError(t, err)
		_, err = service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.ErrorIs(t, err, ErrNotConfigured)
		require.ErrorIs(t, err, ErrUnsupported)
		listing, err := service.List(t.Context(), owner("u1"))
		require.NoError(t, err)
		assert.Equal(t, Listing{Creation: Creation{Reason: ReasonNotConfigured}}, listing)
		require.ErrorIs(t, service.Revoke(t.Context(), owner("u1"), 1), ErrNotConfigured)
	})
}

func TestService_Create_AppliesTheNamedLimits(t *testing.T) {
	t.Run("live keys per agent", func(t *testing.T) {
		env := newTestEnv(t, nil)
		for range DefaultLimits.MaxKeysPerAgent {
			_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
			require.NoError(t, err)
			env.clock.Advance(10 * time.Minute)
		}
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.ErrorIs(t, err, ErrKeyLimit)
		assert.Len(t, env.fake.Tokens("coding-agent-claude-code-u1"), DefaultLimits.MaxKeysPerAgent)
		_, err = env.service.Create(t.Context(), owner("u1"), AgentPi, 0)
		require.NoError(t, err, "the cap is per agent")
	})
	t.Run("expired and revoked keys do not count", func(t *testing.T) {
		env := newTestEnv(t, nil)
		name := AccountName(AgentClaudeCode, "u1")
		env.fake.AddAccount(grafanafake.Account{Name: name, Roles: wantRoles()})
		past := env.clock.Now().Add(-time.Hour)
		for range DefaultLimits.MaxKeysPerAgent - 1 {
			env.fake.AddToken(name, func(token *grafanafake.Token) { token.Expiration = &past })
		}
		env.fake.AddToken(name, func(token *grafanafake.Token) { token.Revoked = true })
		env.fake.AddToken(name, nil)
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.NoError(t, err)
	})
	t.Run("creations per window", func(t *testing.T) {
		env := newTestEnv(t, func(_ *grafanafake.Grafana, config *Config) { config.Limits.MaxKeysPerAgent = 100 })
		for range DefaultLimits.MaxCreationsPerWindow {
			_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
			require.NoError(t, err)
		}
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		var limited *RateLimitedError
		require.ErrorAs(t, err, &limited)
		assert.Positive(t, limited.RetryAfter)
		assert.LessOrEqual(t, limited.RetryAfter, DefaultLimits.CreationWindow)
		_, err = env.service.Create(t.Context(), owner("u2"), AgentClaudeCode, 0)
		require.NoError(t, err, "another user has their own window")
		env.clock.Advance(DefaultLimits.CreationWindow)
		_, err = env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		require.NoError(t, err, "the window ends")
	})
	t.Run("a failed attempt counts", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.NoRoleAssignment = true })
		for range DefaultLimits.MaxCreationsPerWindow {
			_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
			require.ErrorIs(t, err, ErrNoRoleAssignment)
		}
		_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
		var limited *RateLimitedError
		require.ErrorAs(t, err, &limited)
	})
}

func TestService_Create_ConcurrentRequestsStayWithinTheKeyCap(t *testing.T) {
	env := newTestEnv(t, func(_ *grafanafake.Grafana, config *Config) { config.Limits.MaxCreationsPerWindow = 100 })
	var wg sync.WaitGroup
	var succeeded, capped atomic.Int32
	for range 16 {
		wg.Go(func() {
			_, err := env.service.Create(context.Background(), owner("u1"), AgentClaudeCode, 0)
			switch {
			case err == nil:
				succeeded.Add(1)
			case assert.ErrorIs(t, err, ErrKeyLimit):
				capped.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, DefaultLimits.MaxKeysPerAgent, succeeded.Load())
	assert.EqualValues(t, 16-DefaultLimits.MaxKeysPerAgent, capped.Load())
	assert.Len(t, env.fake.Accounts(), 1)
	assert.Len(t, env.fake.Tokens("coding-agent-claude-code-u1"), DefaultLimits.MaxKeysPerAgent)
}

func TestService_ListAndRevoke_AreScopedToTheUsersOwnAccounts(t *testing.T) {
	env := newTestEnv(t, nil)
	mine, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
	require.NoError(t, err)
	env.clock.Advance(time.Minute)
	minePi, err := env.service.Create(t.Context(), owner("u1"), AgentPi, 30*day)
	require.NoError(t, err)
	theirs, err := env.service.Create(t.Context(), owner("u12"), AgentClaudeCode, 0)
	require.NoError(t, err)
	other := env.fake.AddAccount(grafanafake.Account{Name: "ops-bot", Role: "Admin"})
	foreign := env.fake.AddToken(other.Name, nil)

	listing, err := env.service.List(t.Context(), owner("u1"))
	require.NoError(t, err)
	require.True(t, listing.Creation.Available)
	require.Len(t, listing.Keys, 2)
	assert.Equal(t, minePi.ID, listing.Keys[0].ID, "newest first")
	assert.Equal(t, AgentPi, listing.Keys[0].Agent)
	assert.NotNil(t, listing.Keys[0].ExpiresAt)
	assert.Equal(t, mine.ID, listing.Keys[1].ID)
	assert.Equal(t, AgentClaudeCode, listing.Keys[1].Agent)
	assert.Nil(t, listing.Keys[1].ExpiresAt)

	others, err := env.service.List(t.Context(), owner("u12"))
	require.NoError(t, err)
	require.Len(t, others.Keys, 1)
	assert.Equal(t, theirs.ID, others.Keys[0].ID)

	for name, id := range map[string]int64{"another user's key": theirs.ID, "a key of an unrelated account": foreign.ID, "an unknown key": 999999} {
		t.Run("revoke "+name, func(t *testing.T) {
			require.ErrorIs(t, env.service.Revoke(t.Context(), owner("u1"), id), ErrKeyNotFound)
		})
	}
	assert.True(t, env.fake.Authenticates(theirs.Secret), "the other user's key still works")
	assert.True(t, env.fake.Authenticates(foreign.Secret), "an unrelated account's token is untouched")

	require.NoError(t, env.service.Revoke(t.Context(), owner("u1"), mine.ID))
	assert.False(t, env.fake.Authenticates(mine.Secret), "a revoked key is refused by Grafana")
	assert.True(t, env.fake.Authenticates(minePi.Secret))
	require.ErrorIs(t, env.service.Revoke(t.Context(), owner("u1"), mine.ID), ErrKeyNotFound)
	listing, err = env.service.List(t.Context(), owner("u1"))
	require.NoError(t, err)
	require.Len(t, listing.Keys, 1)
	assert.Equal(t, minePi.ID, listing.Keys[0].ID)
}

func TestService_List_ReportsExpiryAndLastUse(t *testing.T) {
	env := newTestEnv(t, nil)
	name := AccountName(AgentCodex, "u1")
	env.fake.AddAccount(grafanafake.Account{Name: name, Roles: wantRoles()})
	used := env.clock.Now().Add(-time.Minute)
	past := env.clock.Now().Add(-time.Hour)
	env.fake.AddToken(name, func(token *grafanafake.Token) { token.LastUsedAt = &used })
	env.fake.AddToken(name, func(token *grafanafake.Token) { token.Expiration = &past })
	env.fake.AddToken(name, func(token *grafanafake.Token) { token.Revoked = true })

	listing, err := env.service.List(t.Context(), owner("u1"))
	require.NoError(t, err)
	require.Len(t, listing.Keys, 2, "a revoked key is not listed")
	var lastUsed, expired int
	for _, key := range listing.Keys {
		assert.Equal(t, AgentCodex, key.Agent)
		if key.LastUsedAt != nil {
			lastUsed++
			assert.True(t, used.Equal(*key.LastUsedAt))
		}
		if key.Expired {
			expired++
		}
	}
	assert.Equal(t, 1, lastUsed)
	assert.Equal(t, 1, expired)
}

func TestService_List_ExplainsWhyCreationIsUnavailable(t *testing.T) {
	t.Run("Grafana OSS", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.NoRoleAssignment = true })
		listing, err := env.service.List(t.Context(), owner("u1"))
		require.NoError(t, err)
		assert.Equal(t, Listing{Creation: Creation{Reason: ReasonNoRoleAssignment}}, listing)
		assert.NotContains(t, strings.Join(env.fake.Calls(), " "), "serviceaccounts", "no account is read")
	})
	t.Run("a namespace the credentials do not serve", func(t *testing.T) {
		env := newTestEnv(t, nil)
		listing, err := env.service.List(t.Context(), Owner{Namespace: "org-2", UID: "u1"})
		require.NoError(t, err)
		assert.Equal(t, Listing{Creation: Creation{Reason: ReasonNamespace}}, listing)
	})
}

func TestService_RefusesNamespacesTheCredentialsDoNotServe(t *testing.T) {
	env := newTestEnv(t, nil)
	for _, namespace := range []string{"org-2", "org-1", "stacks-0", "other", ""} {
		t.Run(namespace, func(t *testing.T) {
			owner := Owner{Namespace: namespace, UID: "u1"}
			_, err := env.service.Create(t.Context(), owner, AgentClaudeCode, 0)
			require.ErrorIs(t, err, grafanaapi.ErrNamespace)
			require.ErrorIs(t, env.service.Revoke(t.Context(), owner, 1), grafanaapi.ErrNamespace)
		})
	}
	assert.Empty(t, env.fake.Accounts())
	for _, call := range env.fake.Calls() {
		assert.Equal(t, "GET /api/user", call, "only the organization lookup reaches Grafana")
	}
	_, err := env.service.Create(t.Context(), Owner{Namespace: "stacks-5", UID: "u1"}, AgentClaudeCode, 0)
	require.NoError(t, err, "a stack namespace is organization 1")
}

func TestService_AuditsCreationAndRevocationWithoutTheToken(t *testing.T) {
	env := newTestEnv(t, nil)
	created, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 90*day)
	require.NoError(t, err)
	require.NoError(t, env.service.Revoke(t.Context(), owner("u1"), created.ID))
	_, err = env.service.Create(t.Context(), owner("u1"), "copilot", 0)
	require.Error(t, err)

	entries := logEntries(t, env.logs)
	require.Len(t, entries, 3)
	assert.Equal(t, "coding_agent_key_created", entries[0]["event"])
	assert.Equal(t, "user:u1", entries[0]["actor"])
	assert.Equal(t, testNamespace, entries[0]["namespace"])
	assert.Equal(t, "claude-code", entries[0]["agent"])
	assert.Equal(t, "coding-agent-claude-code-u1", entries[0]["service_account"])
	assert.EqualValues(t, created.ID, entries[0]["token_id"])
	assert.Equal(t, true, entries[0]["expires"])
	assert.Contains(t, entries[0], "service_account_id")
	assert.Equal(t, "coding_agent_key_revoked", entries[1]["event"])
	assert.Equal(t, "user:u1", entries[1]["actor"])
	assert.EqualValues(t, created.ID, entries[1]["token_id"])
	assert.Equal(t, "coding_agent_key_create_failed", entries[2]["event"])
	assert.Equal(t, "invalid", entries[2]["class"])

	for _, private := range []string{created.Secret, testManagedToken} {
		assert.NotContains(t, env.logs.String(), private, "no credential is logged")
	}
}

func TestService_FailureLogsNameTheClassOnly(t *testing.T) {
	env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
	_, err := env.service.Create(t.Context(), owner("u1"), AgentClaudeCode, 0)
	require.Error(t, err)
	entries := logEntries(t, env.logs)
	require.NotEmpty(t, entries)
	last := entries[len(entries)-1]
	assert.Equal(t, "coding_agent_key_create_failed", last["event"])
	assert.Equal(t, "grafana_403", last["class"])
	assert.NotContains(t, env.logs.String(), "Permissions needed", "Grafana's message is not logged")
}

func TestNewService_RequiresItsConfiguration(t *testing.T) {
	valid := Config{Roles: NewRoles(testPluginID, testGroup), Limits: DefaultLimits, Logger: slog.New(slog.DiscardHandler)}
	for name, mutate := range map[string]func(*Config){
		"logger":          func(c *Config) { c.Logger = nil },
		"invoker role":    func(c *Config) { c.Roles.Invoker = "" },
		"app access role": func(c *Config) { c.Roles.AppAccess = "" },
		"key cap":         func(c *Config) { c.Limits.MaxKeysPerAgent = 0 },
		"creation cap":    func(c *Config) { c.Limits.MaxCreationsPerWindow = 0 },
		"creation window": func(c *Config) { c.Limits.CreationWindow = 0 },
		"maximum expiry":  func(c *Config) { c.Limits.MaxExpiry = time.Hour },
	} {
		t.Run(name, func(t *testing.T) {
			config := valid
			mutate(&config)
			_, err := NewService(config)
			require.Error(t, err)
		})
	}
	_, err := NewService(valid)
	require.NoError(t, err)
}
