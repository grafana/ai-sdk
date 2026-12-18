package codingagentkeys

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
)

func TestOwnerAccountFromAuth(t *testing.T) {
	const namespace, uid, principal = "stacks-17", "sa_UID", "service-account:sa_UID"
	for _, tc := range []struct {
		name, namespace, subject, identifier, principal string
		kind                                            types.IdentityType
		want                                            OwnerAccount
	}{
		{"numeric subject", namespace, "service-account:17", uid, principal, types.TypeServiceAccount, OwnerAccount{17, uid}},
		{"wrong principal", namespace, "service-account:17", uid, "service-account:other", types.TypeServiceAccount, OwnerAccount{}},
		{"other stack", "stacks-19", "service-account:17", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"wildcard", "*", "service-account:17", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"user", namespace, "user:17", uid, "user:sa_UID", types.TypeUser, OwnerAccount{}},
		{"subject type mismatch", namespace, "user:17", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"UID is not subject", namespace, "service-account:sa_UID", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"not canonical decimal", namespace, "service-account:+17", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"zero subject", namespace, "service-account:0", uid, principal, types.TypeServiceAccount, OwnerAccount{}},
		{"no UID", namespace, "service-account:17", "", "service-account:", types.TypeServiceAccount, OwnerAccount{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var claims authn.Claims[authn.AccessTokenClaims]
			claims.Rest.Namespace = tc.namespace
			claims.Rest.Actor = &authn.ActorClaims{Subject: "access-policy:router", Actor: &authn.ActorClaims{
				Subject: tc.subject, IDTokenClaims: authn.IDTokenClaims{Type: tc.kind, Identifier: tc.identifier},
			}}
			info := authn.NewAccessTokenAuthInfo(claims)
			assert.Equal(t, tc.want, OwnerAccountFromAuth(info, namespace, tc.principal))
		})
	}
}

type ownerReader struct {
	Grafana
	get func(context.Context, int64) (Account, error)
}

func (r ownerReader) GetAccount(ctx context.Context, id int64) (Account, error) {
	return r.get(ctx, id)
}

func TestOwnerLookup_RequiresMatchingAccount(t *testing.T) {
	const namespace = "stacks-17"
	ref := OwnerAccount{17, "sa_ID"}
	good := Account{ID: ref.ID, OrgID: 1, UID: ref.UID, Name: "coding-agent-user_UID"}
	for _, tc := range []struct {
		name   string
		mutate func(*Account)
		err    error
		want   string
	}{
		{name: "matched", want: "user_UID"},
		{name: "wrong ID", mutate: func(a *Account) { a.ID++ }},
		{name: "wrong org", mutate: func(a *Account) { a.OrgID++ }},
		{name: "wrong UID", mutate: func(a *Account) { a.UID += "-other" }},
		{name: "missing fields", mutate: func(a *Account) { *a = Account{} }},
		{name: "not coding agent", mutate: func(a *Account) { a.Name = "other-account" }},
		{name: "case mismatch", mutate: func(a *Account) { a.Name = "Coding-agent-user_UID" }},
		{name: "invalid suffix", mutate: func(a *Account) { a.Name = "coding-agent-user@example.test" }},
		{name: "oversize suffix", mutate: func(a *Account) { a.Name = "coding-agent-" + strings.Repeat("u", 41) }},
		{name: "timeout", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads int
			lookup := NewOwnerLookup(func(_ context.Context, ns string) (Grafana, error) {
				assert.Equal(t, namespace, ns)
				return ownerReader{get: func(_ context.Context, id int64) (Account, error) {
					assert.Equal(t, ref.ID, id)
					reads++
					account := good
					if tc.mutate != nil {
						tc.mutate(&account)
					}
					return account, tc.err
				}}, nil
			})
			assert.Empty(t, lookup.Resolve(t.Context(), "default", ref))
			assert.Empty(t, lookup.Resolve(t.Context(), namespace, OwnerAccount{}))
			for range 2 {
				assert.Equal(t, tc.want, lookup.Resolve(t.Context(), namespace, ref))
			}
			assert.Equal(t, 1, reads, "cache misses and hits")
		})
	}
}

func TestOwnerLookup_CapacityAndBudget(t *testing.T) {
	started := make(chan struct{}, ownerReads)
	finished := make(chan string, ownerReads)
	lookup := NewOwnerLookup(func(ctx context.Context, _ string) (Grafana, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, errors.New("unavailable")
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for i := range ownerReads {
		go func() { finished <- lookup.Resolve(ctx, "stacks-1", OwnerAccount{int64(i + 1), "uid"}) }()
	}
	for range ownerReads {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("lookup did not start")
		}
	}
	assert.Empty(t, lookup.Resolve(ctx, "stacks-2", OwnerAccount{1, "uid"}), "saturated lookups must not wait")
	cancel()
	for range ownerReads {
		select {
		case owner := <-finished:
			assert.Empty(t, owner)
		case <-time.After(time.Second):
			t.Fatal("lookup did not honor cancellation")
		}
	}
}
