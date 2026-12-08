package codingagentkeys

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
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
	config := Config{Roles: NewRoles(testPluginID, testGroup), Logger: slog.New(slog.NewJSONHandler(&lockedWriter{w: logs}, nil)), Now: clock.Now}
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
	created, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.NoError(t, err)

	assert.Equal(t, "coding-agent-u1", created.ServiceAccount)
	assert.Nil(t, created.ExpiresAt)
	require.NotEmpty(t, created.Secret)
	accounts := env.fake.Accounts()
	require.Len(t, accounts, 1)
	account := accounts["coding-agent-u1"]
	assert.Equal(t, "None", account.Role, "no basic role")
	assert.ElementsMatch(t, wantRoles(), account.Roles, "exactly the invoker role and the Gateway-only app access role")
	assert.False(t, account.Disabled)
	tokens := env.fake.Tokens(account.Name)
	require.Len(t, tokens, 1)
	assert.Equal(t, created.ID, tokens[0].ID)
	assert.True(t, env.fake.Authenticates(created.Secret))

	again, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.NoError(t, err)
	assert.NotEqual(t, created.ID, again.ID)
	assert.Len(t, env.fake.Accounts(), 1, "one account for the user, whatever the agent")
	assert.Len(t, env.fake.Tokens(account.Name), 2)

	_, err = env.service.Create(t.Context(), owner("u2"), 0)
	require.NoError(t, err)
	assert.Len(t, env.fake.Accounts(), 2, "another user has their own account")
}

func TestService_Create_RefusesInvalidRequestsBeforeCallingGrafana(t *testing.T) {
	maxDays := maxExpiryDays
	for _, tc := range []struct {
		name      string
		uid       string
		expiresIn time.Duration
		want      error
	}{
		{name: "empty user", uid: "", want: ErrInvalidUser},
		{name: "user with a separator", uid: "u1/../admin", want: ErrInvalidUser},
		{name: "user with a space", uid: "u 1", want: ErrInvalidUser},
		{name: "user too long", uid: strings.Repeat("a", 41), want: ErrInvalidUser},
		{name: "less than a day", uid: "u1", expiresIn: 12 * time.Hour, want: ErrInvalidExpiry},
		{name: "not whole days", uid: "u1", expiresIn: 36 * time.Hour, want: ErrInvalidExpiry},
		{name: "negative", uid: "u1", expiresIn: -day, want: ErrInvalidExpiry},
		{name: "past the maximum", uid: "u1", expiresIn: time.Duration(maxDays+1) * day, want: ErrInvalidExpiry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			_, err := env.service.Create(t.Context(), owner(tc.uid), tc.expiresIn)
			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, env.fake.Calls(), "nothing reaches Grafana")
		})
	}
	t.Run("the maximum is allowed", func(t *testing.T) {
		env := newTestEnv(t, nil)
		created, err := env.service.Create(t.Context(), owner("u1"), time.Duration(maxDays)*day)
		require.NoError(t, err)
		require.NotNil(t, created.ExpiresAt)
		assert.Equal(t, env.clock.Now().Add(maxExpiryDays*day), *created.ExpiresAt)
		tokens := env.fake.Tokens("coding-agent-u1")
		require.Len(t, tokens, 1)
		require.NotNil(t, tokens[0].Expiration)
		assert.Equal(t, *created.ExpiresAt, *tokens[0].Expiration)
	})
}

func TestService_Create_ChecksTheAccountBeforeChangingRolesOrCreatingAToken(t *testing.T) {
	name := AccountName("u1")
	for _, tc := range []struct {
		name    string
		account grafanafake.Account
		refused bool
		fixed   bool
	}{
		{name: "an Editor basic role", account: grafanafake.Account{Name: name, Role: "Editor", Roles: wantRoles()[:1]}, refused: true},
		{name: "a Viewer basic role", account: grafanafake.Account{Name: name, Role: "Viewer", Roles: wantRoles()[:1]}, refused: true},
		{name: "an Admin basic role", account: grafanafake.Account{Name: name, Role: "Admin", Roles: wantRoles()[:1]}, refused: true},
		{name: "disabled", account: grafanafake.Account{Name: name, Disabled: true, Roles: wantRoles()[:1]}, refused: true},
		{name: "managed for an app", account: grafanafake.Account{Name: name, External: true, Roles: wantRoles()[:1]}, refused: true},
		{name: "an extra role besides the two", account: grafanafake.Account{Name: name, Roles: append(wantRoles(), "fixed:dashboards:writer")}, refused: true},
		{name: "an extra role and one missing", account: grafanafake.Account{Name: name, Roles: []string{wantRoles()[0], "fixed:dashboards:writer"}}, refused: true},
		{name: "only another role", account: grafanafake.Account{Name: name, Roles: []string{"fixed:dashboards:writer"}}, refused: true},
		{name: "only the invoker role is completed", account: grafanafake.Account{Name: name, Roles: []string{wantRoles()[0]}}, fixed: true},
		{name: "no roles are completed", account: grafanafake.Account{Name: name}, fixed: true},
		{name: "the right roles", account: grafanafake.Account{Name: name, Roles: wantRoles()}, fixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			seeded := env.fake.AddAccount(tc.account)
			created, err := env.service.Create(t.Context(), owner("u1"), 0)
			if tc.refused {
				require.ErrorIs(t, err, ErrAccountUnusable)
				assert.Empty(t, env.fake.Tokens(name), "no token is created for an account that fails its checks")
				assert.Contains(t, env.fake.Accounts(), name, "the administrator's account is left alone")
				assert.Equal(t, seeded.Role, env.fake.Accounts()[name].Role)
				assert.ElementsMatch(t, seeded.Roles, env.fake.Accounts()[name].Roles, "no role is added or removed")
				assert.NotContains(t, strings.Join(env.fake.Calls(), " "), "POST /api/access-control", "no role assignment is attempted")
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
	name := AccountName("u1")
	extra := wantRoles()[:1]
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
			_, err := env.service.Create(t.Context(), owner("u1"), 0)
			require.ErrorIs(t, err, ErrAccountUnusable)
			assert.Equal(t, extra, env.fake.Accounts()[name].Roles, "the roles are not changed")
			assert.NotContains(t, strings.Join(env.fake.Calls(), " "), "POST /api/access-control", "no role assignment is attempted")
			assert.Empty(t, env.fake.Tokens(name))
		})
	}
}

func TestService_Create_RefusesAUserWhoseAccountNameConflicts(t *testing.T) {
	env := newTestEnv(t, nil)
	_, err := env.service.Create(t.Context(), owner("alice"), 0)
	require.NoError(t, err)
	_, err = env.service.Create(t.Context(), owner("Alice"), 0)
	require.ErrorIs(t, err, ErrAccountUnusable, "Grafana lowercases the login, so another user's account has it")
	assert.Len(t, env.fake.Accounts(), 1)
	assert.Len(t, env.fake.Tokens("coding-agent-alice"), 1)
	assert.Empty(t, env.fake.Tokens("coding-agent-Alice"))
}

func TestService_Create_NeverTouchesAnotherUsersAccount(t *testing.T) {
	env := newTestEnv(t, nil)
	other := env.fake.AddAccount(grafanafake.Account{Name: AccountName("u12"), Roles: wantRoles()})
	admin := env.fake.AddAccount(grafanafake.Account{Name: "ops-bot", Role: "Admin"})

	created, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.NoError(t, err)
	assert.Equal(t, "coding-agent-u1", created.ServiceAccount)
	assert.Empty(t, env.fake.Tokens(other.Name), "u12 shares the prefix u1 but is another user")
	assert.Empty(t, env.fake.Tokens(admin.Name))
}

func TestService_Create_LeavesTheAccountWhenALaterStepFails(t *testing.T) {
	name := AccountName("u1")
	t.Run("role assignment refused, then accepted", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, grafanaapi.ErrForbidden)
		account, ok := env.fake.Accounts()[name]
		require.True(t, ok, "no request deletes the account, which concurrent requests of the user share")
		assert.Equal(t, "None", account.Role)
		assert.Empty(t, account.Roles, "it holds no permission")
		assert.Empty(t, env.fake.Tokens(name))

		env.fake.RefuseRoleChanges = false
		created, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err, "the next creation completes the account it left")
		assert.ElementsMatch(t, wantRoles(), env.fake.Accounts()[name].Roles)
		assert.True(t, env.fake.Authenticates(created.Secret))
		assert.Len(t, env.fake.Accounts(), 1)
	})
	t.Run("an account that was there is kept", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
		env.fake.AddAccount(grafanafake.Account{Name: name, Roles: wantRoles()[:1]})
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, grafanaapi.ErrForbidden)
		assert.Len(t, env.fake.Accounts(), 1)
		assert.Equal(t, wantRoles()[:1], env.fake.Accounts()[name].Roles)
		assert.Empty(t, env.fake.Tokens(name))
	})
	t.Run("the instance refuses the expiry", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.MaxSecondsToLive = int64(7 * 24 * 3600) })
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, grafanaapi.ErrExpiryRefused)
		assert.ErrorContains(t, err, "Number of seconds before expiration should be set")
		assert.Contains(t, env.fake.Accounts(), name)
		assert.Empty(t, env.fake.Tokens(name), "no key is created")
	})
}

func TestService_Create_SurfacesTheInstanceExpiryLimits(t *testing.T) {
	t.Run("a limit on the token lifetime", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.MaxSecondsToLive = int64(7 * 24 * 3600) })
		_, err := env.service.Create(t.Context(), owner("u1"), 30*day)
		require.ErrorIs(t, err, grafanaapi.ErrExpiryRefused)
		assert.ErrorContains(t, err, "Number of seconds before expiration is greater than the global limit")

		created, err := env.service.Create(t.Context(), owner("u1"), 7*day)
		require.NoError(t, err)
		assert.True(t, env.fake.Authenticates(created.Secret))
	})
	t.Run("a limit in days: the JSON refusal is relayed, the plain-text one is a failure of Grafana", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.TokenExpirationDayLimit = 30 })
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, grafanaapi.ErrExpiryRefused)
		assert.ErrorContains(t, err, "Cannot create token with no expiration date when service_accounts.token_expiration_day_limit is set")
		_, err = env.service.Create(t.Context(), owner("u1"), 90*day)
		require.Error(t, err)
		require.NotErrorIs(t, err, grafanaapi.ErrExpiryRefused, "Grafana words this refusal as plain text, which has no status to read")
		assert.Equal(t, "grafana_unavailable", classify(err).class)
		assert.NotContains(t, classify(err).message, "exceeds", "Grafana's text is not relayed")
		assert.Empty(t, env.fake.Tokens(AccountName("u1")))
		_, err = env.service.Create(t.Context(), owner("u1"), 30*day)
		require.NoError(t, err)
	})
}

func TestService_Create_IsUnsupportedWithoutRoleAssignmentAndCreatesNothing(t *testing.T) {
	t.Run("Grafana OSS", func(t *testing.T) {
		env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.NoRoleAssignment = true })
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, ErrNoRoleAssignment)
		assert.Empty(t, env.fake.Accounts())
		assert.Equal(t, []string{"GET /api/user", "GET /api/access-control/status"}, env.fake.Calls(), "only the capability probe reaches Grafana")
	})
	t.Run("no Grafana credentials", func(t *testing.T) {
		service, err := NewService(Config{Roles: NewRoles(testPluginID, testGroup), Logger: slog.New(slog.DiscardHandler)})
		require.NoError(t, err)
		_, err = service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, ErrNotConfigured)
		listing, err := service.List(t.Context(), owner("u1"))
		require.NoError(t, err)
		assert.Equal(t, Listing{Creation: Creation{Reason: ReasonNotConfigured}}, listing)
		require.ErrorIs(t, service.Revoke(t.Context(), owner("u1"), 1), ErrNotConfigured)
	})
}

func TestService_Create_AppliesTheNamedLimits(t *testing.T) {
	t.Run("live keys per user", func(t *testing.T) {
		env := newTestEnv(t, nil)
		for range maxKeys {
			_, err := env.service.Create(t.Context(), owner("u1"), 0)
			require.NoError(t, err)
		}
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, ErrKeyLimit)
		assert.Len(t, env.fake.Tokens("coding-agent-u1"), maxKeys)
		_, err = env.service.Create(t.Context(), owner("u2"), 0)
		require.NoError(t, err, "the cap is per user")
	})
	t.Run("expired and revoked keys do not count", func(t *testing.T) {
		env := newTestEnv(t, nil)
		name := AccountName("u1")
		env.fake.AddAccount(grafanafake.Account{Name: name, Roles: wantRoles()})
		past := env.clock.Now().Add(-time.Hour)
		for range maxKeys - 1 {
			env.fake.AddToken(name, func(token *grafanafake.Token) { token.Expiration = &past })
		}
		env.fake.AddToken(name, func(token *grafanafake.Token) { token.Revoked = true })
		env.fake.AddToken(name, nil)
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err)
	})
}

func TestService_Create_ConcurrentFirstCreationsShareOneAccount(t *testing.T) {
	env := newTestEnv(t, nil)
	var wg sync.WaitGroup
	var created, capped atomic.Int32
	for range 16 {
		wg.Go(func() {
			_, err := env.service.Create(context.Background(), owner("u1"), 0)
			switch {
			case err == nil:
				created.Add(1)
			case assert.ErrorIs(t, err, ErrKeyLimit):
				capped.Add(1)
			}
		})
	}
	wg.Wait()
	assert.GreaterOrEqual(t, int(created.Load()), maxKeys, "the cap is checked before creation, so requests that ran together can exceed it")
	assert.EqualValues(t, 16, created.Load()+capped.Load())
	accounts := env.fake.Accounts()
	require.Len(t, accounts, 1, "concurrent requests share the one account")
	account := accounts["coding-agent-u1"]
	assert.Equal(t, "None", account.Role)
	assert.ElementsMatch(t, wantRoles(), account.Roles)
	assert.Len(t, env.fake.Tokens("coding-agent-u1"), int(created.Load()))
}

// racingGrafana makes another request create the account between the
// Gateway's search and its creation: it adds the account to Grafana first, so
// that Grafana refuses the Gateway's creation as a name conflict.
type racingGrafana struct {
	Grafana
	fake    *grafanafake.Grafana
	account grafanafake.Account
}

func (r racingGrafana) CreateServiceAccount(ctx context.Context, namespace, name string) (grafanaapi.Account, error) {
	r.fake.AddAccount(r.account)
	return r.Grafana.CreateServiceAccount(ctx, namespace, name)
}

// answeringGrafana changes what Grafana's answer to a creation says about the
// account, as another Grafana version or a change by an administrator might.
type answeringGrafana struct {
	Grafana
	answer func(*grafanaapi.Account)
}

func (a answeringGrafana) CreateServiceAccount(ctx context.Context, namespace, name string) (grafanaapi.Account, error) {
	account, err := a.Grafana.CreateServiceAccount(ctx, namespace, name)
	a.answer(&account)
	return account, err
}

func TestService_Create_ChecksTheAccountItCreated(t *testing.T) {
	name := AccountName("u1")
	for _, tc := range []struct {
		name   string
		answer func(*grafanaapi.Account)
	}{
		{name: "an Editor basic role", answer: func(a *grafanaapi.Account) { a.Role = "Editor" }},
		{name: "disabled", answer: func(a *grafanaapi.Account) { a.Disabled = true }},
		{name: "managed for an app", answer: func(a *grafanaapi.Account) { a.External = true }},
		{name: "another name", answer: func(a *grafanaapi.Account) { a.Name = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, func(fake *grafanafake.Grafana, config *Config) {
				config.Grafana = answeringGrafana{Grafana: newTestClient(t, fake), answer: tc.answer}
			})
			_, err := env.service.Create(t.Context(), owner("u1"), 0)
			require.ErrorIs(t, err, ErrAccountUnusable)
			assert.Empty(t, env.fake.Tokens(name))
			assert.Empty(t, env.fake.Accounts()[name].Roles, "no role is assigned to it")
		})
	}
}

func TestService_Create_ALostCreationRaceChecksTheAccountThatWon(t *testing.T) {
	name := AccountName("u1")
	race := func(account grafanafake.Account) func(*grafanafake.Grafana, *Config) {
		return func(fake *grafanafake.Grafana, config *Config) {
			config.Grafana = racingGrafana{Grafana: newTestClient(t, fake), fake: fake, account: account}
		}
	}
	t.Run("a usable account is used, completed and left in place", func(t *testing.T) {
		env := newTestEnv(t, race(grafanafake.Account{Name: name}))
		created, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err)
		assert.True(t, env.fake.Authenticates(created.Secret))
		account := env.fake.Accounts()[name]
		assert.Equal(t, "None", account.Role)
		assert.ElementsMatch(t, wantRoles(), account.Roles, "the account the other request made gets the same roles")
		assert.Len(t, env.fake.Accounts(), 1)
	})
	t.Run("an account with another role is refused and keeps its roles", func(t *testing.T) {
		env := newTestEnv(t, race(grafanafake.Account{Name: name, Roles: []string{"fixed:dashboards:writer"}}))
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.ErrorIs(t, err, ErrAccountUnusable)
		assert.Equal(t, []string{"fixed:dashboards:writer"}, env.fake.Accounts()[name].Roles)
		assert.Empty(t, env.fake.Tokens(name))
	})
	for _, tc := range []struct {
		name    string
		account grafanafake.Account
	}{
		{name: "an Editor account", account: grafanafake.Account{Name: name, Role: "Editor"}},
		{name: "a disabled account", account: grafanafake.Account{Name: name, Disabled: true}},
	} {
		t.Run("an unusable account is refused and left alone: "+tc.name, func(t *testing.T) {
			env := newTestEnv(t, race(tc.account))
			_, err := env.service.Create(t.Context(), owner("u1"), 0)
			require.ErrorIs(t, err, ErrAccountUnusable)
			assert.Empty(t, env.fake.Tokens(name))
			assert.Contains(t, env.fake.Accounts(), name, "the account is not the one this request created, so it is not deleted")
			assert.NotContains(t, strings.Join(env.fake.Calls(), " "), "POST /api/access-control", "no role assignment is attempted")
		})
	}
}

// concurrentAdds adds each role that the Gateway adds before the Gateway does,
// as a concurrent request of the same user would, so that Grafana refuses the
// Gateway's own addition.
type concurrentAdds struct{ Grafana }

func (c concurrentAdds) AddServiceAccountRole(ctx context.Context, namespace string, id int64, roleUID string) error {
	if err := c.Grafana.AddServiceAccountRole(ctx, namespace, id, roleUID); err != nil {
		return err
	}
	return c.Grafana.AddServiceAccountRole(ctx, namespace, id, roleUID)
}

func TestService_Create_ARoleAConcurrentRequestAddedIsThere(t *testing.T) {
	name := AccountName("u1")
	env := newTestEnv(t, func(fake *grafanafake.Grafana, config *Config) {
		config.Grafana = concurrentAdds{Grafana: newTestClient(t, fake)}
	})
	created, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.NoError(t, err, "a refused addition of a role that is there is not a failure")
	assert.ElementsMatch(t, wantRoles(), env.fake.Accounts()[name].Roles)
	assert.True(t, env.fake.Authenticates(created.Secret))
}

// extraRoleAppears assigns another role to the account while the Gateway adds
// one, as an administrator might, and has Grafana refuse the Gateway's addition.
type extraRoleAppears struct{ Grafana }

func (e extraRoleAppears) AddServiceAccountRole(ctx context.Context, namespace string, id int64, _ string) error {
	if err := e.Grafana.AddServiceAccountRole(ctx, namespace, id, grafanaapi.RoleUID("fixed:dashboards:writer")); err != nil {
		return err
	}
	return grafanaapi.ErrForbidden
}

func TestService_Create_ARoleThatAppearsWhileAddingRefusesTheAccount(t *testing.T) {
	name := AccountName("u1")
	env := newTestEnv(t, func(fake *grafanafake.Grafana, config *Config) {
		config.Grafana = extraRoleAppears{Grafana: newTestClient(t, fake)}
	})
	_, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.ErrorIs(t, err, ErrAccountUnusable, "the account is unusable, not a failure of Grafana")
	assert.Empty(t, env.fake.Tokens(name))
}

func TestService_Create_UsesAsFewGrafanaCallsAsTheChecksNeed(t *testing.T) {
	t.Run("a new account", func(t *testing.T) {
		env := newTestEnv(t, nil)
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"GET /api/user", "GET /api/access-control/status",
			"GET /api/serviceaccounts/search", "POST /api/serviceaccounts",
			"GET /api/access-control/users/101/roles",
			"POST /api/access-control/users/101/roles", "POST /api/access-control/users/101/roles",
			"GET /api/serviceaccounts/101/tokens", "POST /api/serviceaccounts/101/tokens",
		}, normalizeCalls(env.fake.Calls()))
	})
	t.Run("an account that lacks one role", func(t *testing.T) {
		env := newTestEnv(t, nil)
		env.fake.AddAccount(grafanafake.Account{Name: AccountName("u1"), Roles: []string{wantRoles()[1]}})
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"GET /api/user", "GET /api/access-control/status",
			"GET /api/serviceaccounts/search",
			"GET /api/access-control/users/101/roles", "POST /api/access-control/users/101/roles",
			"GET /api/serviceaccounts/101/tokens", "POST /api/serviceaccounts/101/tokens",
		}, normalizeCalls(env.fake.Calls()))
		assert.ElementsMatch(t, wantRoles(), env.fake.Accounts()[AccountName("u1")].Roles)
	})
	t.Run("an account that is already right", func(t *testing.T) {
		env := newTestEnv(t, nil)
		env.fake.AddAccount(grafanafake.Account{Name: AccountName("u1"), Roles: wantRoles()})
		_, err := env.service.Create(t.Context(), owner("u1"), 0)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"GET /api/user", "GET /api/access-control/status",
			"GET /api/serviceaccounts/search",
			"GET /api/access-control/users/101/roles",
			"GET /api/serviceaccounts/101/tokens", "POST /api/serviceaccounts/101/tokens",
		}, normalizeCalls(env.fake.Calls()))
	})
}

// normalizeCalls replaces the IDs the fake assigns, which differ with the
// order of tests, with the ones of a new fake's first account.
func normalizeCalls(calls []string) []string {
	normalized := make([]string, len(calls))
	for i, call := range calls {
		normalized[i] = accountIDPattern.ReplaceAllString(call, "/101/")
	}
	return normalized
}

var accountIDPattern = regexp.MustCompile(`/\d+/`)

func TestService_ListAndRevoke_AreScopedToTheUsersOwnAccounts(t *testing.T) {
	env := newTestEnv(t, nil)
	mine, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.NoError(t, err)
	env.clock.Advance(time.Minute)
	minePi, err := env.service.Create(t.Context(), owner("u1"), 30*day)
	require.NoError(t, err)
	theirs, err := env.service.Create(t.Context(), owner("u12"), 0)
	require.NoError(t, err)
	other := env.fake.AddAccount(grafanafake.Account{Name: "ops-bot", Role: "Admin"})
	foreign := env.fake.AddToken(other.Name, nil)

	listing, err := env.service.List(t.Context(), owner("u1"))
	require.NoError(t, err)
	require.True(t, listing.Creation.Available)
	require.Len(t, listing.Keys, 2)
	assert.Equal(t, minePi.ID, listing.Keys[0].ID, "newest first")
	assert.NotNil(t, listing.Keys[0].ExpiresAt)
	assert.Equal(t, mine.ID, listing.Keys[1].ID)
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
	name := AccountName("u1")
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
			_, err := env.service.Create(t.Context(), owner, 0)
			require.ErrorIs(t, err, grafanaapi.ErrNamespace)
			require.ErrorIs(t, env.service.Revoke(t.Context(), owner, 1), grafanaapi.ErrNamespace)
		})
	}
	assert.Empty(t, env.fake.Accounts())
	for _, call := range env.fake.Calls() {
		assert.Equal(t, "GET /api/user", call, "only the organization lookup reaches Grafana")
	}
	_, err := env.service.Create(t.Context(), Owner{Namespace: "stacks-5", UID: "u1"}, 0)
	require.NoError(t, err, "a stack namespace is organization 1")
}

func TestService_AuditsCreationAndRevocationWithoutTheToken(t *testing.T) {
	env := newTestEnv(t, nil)
	created, err := env.service.Create(t.Context(), owner("u1"), 90*day)
	require.NoError(t, err)
	require.NoError(t, env.service.Revoke(t.Context(), owner("u1"), created.ID))
	_, err = env.service.Create(t.Context(), owner("u1"), 12*time.Hour)
	require.Error(t, err)

	entries := logEntries(t, env.logs)
	require.Len(t, entries, 3)
	assert.Equal(t, "coding_agent_key_created", entries[0]["event"])
	assert.Equal(t, "user:u1", entries[0]["actor"])
	assert.Equal(t, testNamespace, entries[0]["namespace"])
	assert.Equal(t, "coding-agent-u1", entries[0]["service_account"])
	assert.EqualValues(t, created.ID, entries[0]["token_id"])
	assert.Equal(t, true, entries[0]["expires"])
	assert.Contains(t, entries[0], "service_account_id")
	assert.Equal(t, "coding_agent_key_revoked", entries[1]["event"])
	assert.Equal(t, "user:u1", entries[1]["actor"])
	assert.EqualValues(t, created.ID, entries[1]["token_id"])
	assert.Equal(t, "coding_agent_key_create_failed", entries[2]["event"])
	assert.Equal(t, "invalid", entries[2]["class"])
	for _, entry := range entries {
		assert.NotContains(t, entry, "agent", "a key is not tied to an agent")
	}

	for _, private := range []string{created.Secret, testManagedToken} {
		assert.NotContains(t, env.logs.String(), private, "no credential is logged")
	}
}

func TestService_FailureLogsNameTheClassOnly(t *testing.T) {
	env := newTestEnv(t, func(fake *grafanafake.Grafana, _ *Config) { fake.RefuseRoleChanges = true })
	_, err := env.service.Create(t.Context(), owner("u1"), 0)
	require.Error(t, err)
	entries := logEntries(t, env.logs)
	require.NotEmpty(t, entries)
	last := entries[len(entries)-1]
	assert.Equal(t, "coding_agent_key_create_failed", last["event"])
	assert.Equal(t, "grafana_denied", last["class"])
	assert.NotContains(t, env.logs.String(), "Permissions needed", "Grafana's message is not logged")
}

func TestNewService_RequiresItsConfiguration(t *testing.T) {
	valid := Config{Roles: NewRoles(testPluginID, testGroup), Logger: slog.New(slog.DiscardHandler)}
	for name, mutate := range map[string]func(*Config){
		"logger":          func(c *Config) { c.Logger = nil },
		"invoker role":    func(c *Config) { c.Roles.Invoker = "" },
		"app access role": func(c *Config) { c.Roles.AppAccess = "" },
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
