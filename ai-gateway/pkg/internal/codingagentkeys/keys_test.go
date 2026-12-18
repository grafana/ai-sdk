package codingagentkeys

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testGroup      = "aigateway.ext.grafana.app"
	testPlugin     = "grafana-aigateway-app"
	testInvoker    = "fixed:" + testGroup + ":aigateway:modelinvoker"
	testAccess     = "plugins:" + testPlugin + ":coding-agent-access"
	testInvokerUID = "synthetic-invoker-uid"
	testAccessUID  = "synthetic-access-uid"
	testSecret     = "synthetic-issued-credential"
)

type issuerStub struct {
	accounts map[string]Account
	roles    []string
	tokens   map[int64][]Token
	calls    []string
	added    []string
	mintErr  error
	roleErr  error
}

func (g *issuerStub) GetAccount(_ context.Context, id int64) (Account, error) {
	for _, account := range g.accounts {
		if account.ID == id {
			return account, nil
		}
	}
	return Account{}, nil
}

func (g *issuerStub) FindAccount(_ context.Context, name string) (Account, error) {
	return g.accounts[name], nil
}

func (g *issuerStub) CreateAccount(_ context.Context, name string) (Account, error) {
	account := Account{ID: 1, Name: name, Role: "None"}
	g.accounts[name] = account
	return account, nil
}

func (g *issuerStub) Roles(context.Context, int64) ([]string, error) { return g.roles, g.roleErr }

func (g *issuerStub) ListRoleUIDs(context.Context) (map[string]string, error) {
	return map[string]string{testInvoker: testInvokerUID, testAccess: testAccessUID}, nil
}

func (g *issuerStub) AddRole(_ context.Context, _ int64, uid string) error {
	g.added = append(g.added, uid)
	return nil
}

func (g *issuerStub) Tokens(_ context.Context, account int64) ([]Token, error) {
	return g.tokens[account], nil
}

func (g *issuerStub) CreateToken(_ context.Context, account int64, _ string) (string, error) {
	g.calls = append(g.calls, "mint")
	if g.mintErr != nil {
		return "", g.mintErr
	}
	g.tokens[account] = []Token{{ID: 9}}
	return testSecret, nil
}

func (g *issuerStub) DeleteToken(_ context.Context, account, token int64) error {
	g.calls = append(g.calls, "delete")
	for i, current := range g.tokens[account] {
		if current.ID == token {
			g.tokens[account] = append(g.tokens[account][:i:i], g.tokens[account][i+1:]...)
			break
		}
	}
	return nil
}

func (g *issuerStub) issuer(context.Context, string) (Grafana, error) { return g, nil }

func TestService_Keys(t *testing.T) {
	created, used := time.Unix(3, 0), time.Unix(4, 0)
	alice := Account{ID: 1, Name: "coding-agent-alice", Role: "None"}
	bob := Account{ID: 2, Name: "coding-agent-bob", Role: "None"}
	bobTokens := []Token{{ID: 8, Key: Key{CreatedAt: used}}}
	grafana := &issuerStub{accounts: map[string]Account{alice.Name: alice, bob.Name: bob}, roles: []string{testInvoker},
		tokens: map[int64][]Token{
			1: {{ID: 2, Key: Key{CreatedAt: time.Unix(1, 0)}}, {ID: 3, Key: Key{CreatedAt: created, LastUsedAt: &used}}, {ID: 4, Revoked: true, Key: Key{CreatedAt: used}}},
			2: bobTokens,
		}}
	var log bytes.Buffer
	s := New(grafana.issuer, testGroup, testPlugin, slog.New(slog.NewJSONHandler(&log, nil)))
	key, err := s.View(t.Context(), "default", "alice")
	require.NoError(t, err)
	assert.Equal(t, &Key{CreatedAt: created, LastUsedAt: &used}, key)

	token, err := s.Create(t.Context(), "default", "alice")
	require.NoError(t, err)
	assert.Equal(t, testSecret, token)
	assert.Equal(t, []string{testAccessUID}, grafana.added)
	assert.Equal(t, []string{"delete", "delete", "delete", "mint"}, grafana.calls)
	assert.Equal(t, []Token{{ID: 9}}, grafana.tokens[alice.ID])

	require.NoError(t, s.Revoke(t.Context(), "default", "alice"))
	assert.Empty(t, grafana.tokens[alice.ID])
	assert.Equal(t, bobTokens, grafana.tokens[bob.ID])
	assert.Equal(t, alice, grafana.accounts[alice.Name])
	assert.NotContains(t, log.String(), testSecret)
	assert.Contains(t, log.String(), `"actor":"user:alice"`)
	assert.Contains(t, log.String(), `"account":"coding-agent-alice"`)
	assert.Equal(t, 2, bytes.Count(log.Bytes(), []byte("\n")))

	key, err = s.View(t.Context(), "default", "carol")
	require.NoError(t, err)
	assert.Nil(t, key)
	require.NoError(t, s.Revoke(t.Context(), "default", "carol"))
	assert.NotContains(t, grafana.accounts, "coding-agent-carol")
}

func TestService_Create(t *testing.T) {
	const name = "coding-agent-alice"
	valid := Account{ID: 1, Name: name, Role: "None"}
	mintErr := errors.New("mint failed")
	for _, tc := range []struct {
		name    string
		account Account
		roles   []string
		mintErr error
		roleErr error
		want    error
		added   []string
		calls   []string
	}{
		{name: "new account", added: []string{testInvokerUID, testAccessUID}, calls: []string{"mint"}},
		{name: "unexpected name", account: Account{ID: 1, Name: "other", Role: "None"}, want: ErrAccountUnusable},
		{name: "unexpected basic role", account: Account{ID: 1, Name: name, Role: "Editor"}, want: ErrAccountUnusable},
		{name: "unexpected assigned role is not modified", account: valid, roles: []string{testAccess, "fixed:other"}, want: ErrAccountUnusable},
		{name: "role API unavailable", account: valid, roleErr: ErrUnsupported, want: ErrUnsupported},
		{name: "failed mint leaves no old key", account: valid, roles: []string{testInvoker, testAccess}, mintErr: mintErr, want: mintErr, calls: []string{"delete", "mint"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &issuerStub{accounts: make(map[string]Account), roles: tc.roles, tokens: make(map[int64][]Token), mintErr: tc.mintErr, roleErr: tc.roleErr}
			if tc.account.ID != 0 {
				g.accounts[name] = tc.account
				g.tokens[1] = []Token{{ID: 4}}
			}
			s := New(g.issuer, testGroup, testPlugin, slog.New(slog.DiscardHandler))
			_, err := s.Create(t.Context(), "default", "alice")
			require.ErrorIs(t, err, tc.want)
			assert.Equal(t, tc.added, g.added)
			assert.Equal(t, tc.calls, g.calls)
			if tc.want == nil {
				assert.Equal(t, valid, g.accounts[name])
			} else if tc.mintErr != nil {
				assert.Empty(t, g.tokens[1])
			} else {
				assert.Equal(t, []Token{{ID: 4}}, g.tokens[1])
			}
		})
	}
}
