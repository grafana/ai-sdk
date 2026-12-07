package codingagentkeys

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgents_AreAClosedSetWithoutNameCollisions(t *testing.T) {
	assert.Equal(t, []Agent{"claude-code", "opencode", "pi", "codex"}, Agents())
	for _, agent := range Agents() {
		parsed, ok := ParseAgent(string(agent))
		assert.True(t, ok, agent)
		assert.Equal(t, agent, parsed)
	}
	for _, id := range []string{"", "claude", "Claude-Code", " pi", "pi ", "codex-", "copilot", "claude-code-x"} {
		_, ok := ParseAgent(id)
		assert.False(t, ok, id)
	}
	for _, a := range Agents() {
		for _, b := range Agents() {
			if a != b {
				assert.False(t, strings.HasPrefix(string(b), string(a)+"-"), "%s is a hyphen-delimited prefix of %s", a, b)
			}
		}
	}
	uids := []string{"u1", "code", "x", "code-x", "claude-code-x", "pi", "pi-1", "1", "a-b_c", strings.Repeat("z", 40)}
	seen := map[string]string{}
	for _, agent := range Agents() {
		for _, uid := range uids {
			name := AccountName(agent, uid)
			key := string(agent) + "/" + uid
			assert.NotContains(t, seen, name, "%s collides with %s", key, seen[name])
			seen[name] = key
			assert.True(t, strings.HasPrefix(name, "coding-agent-"+string(agent)+"-"))
			assert.True(t, strings.HasSuffix(name, "-"+uid))
		}
	}
}

func TestValidUserUID(t *testing.T) {
	for _, uid := range []string{"u1", "ce9x8yzabc12", "a-b_c", strings.Repeat("a", 40)} {
		assert.True(t, ValidUserUID(uid), uid)
	}
	for _, uid := range []string{"", " ", "a b", "a/b", "a:b", "a\nb", "ü", strings.Repeat("a", 41)} {
		assert.False(t, ValidUserUID(uid), uid)
	}
}

func TestRoles_NamesAndUIDs(t *testing.T) {
	roles := NewRoles("grafana-aigateway-app", "aigateway.ext.grafana.app")
	assert.Equal(t, "fixed:aigateway.ext.grafana.app:aigateway:modelinvoker", roles.Invoker)
	assert.Equal(t, "plugins:grafana-aigateway-app:coding-agent-access", roles.AppAccess)
	assert.Equal(t, []string{roles.Invoker, roles.AppAccess}, roles.Names())
	assert.Equal(t, []string{"fixed_o0IJLvLYnNCPsE4VEuV2oFTJDQg", "plugins_j_fwdfE6hOBNgLvVGLUC2kEvR40"}, roles.UIDs(),
		"the UIDs Grafana derives from the role names")
}

func TestLimits_Defaults(t *testing.T) {
	assert.Equal(t, 5, DefaultLimits.MaxKeysPerAgent)
	assert.Equal(t, 10, DefaultLimits.MaxCreationsPerWindow)
	assert.Equal(t, time.Hour, DefaultLimits.CreationWindow)
	assert.Equal(t, 365, DefaultLimits.MaxExpiryDays())
}

func TestCreationLimiter_BoundsTheUsersItTracks(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	limiter := newCreationLimiter(Limits{MaxCreationsPerWindow: 1, CreationWindow: time.Minute}, func() time.Time { return now })
	for i := range maxTrackedUsers {
		allowed, _ := limiter.allow(string(rune('a'+i%26)) + "/" + strings.Repeat("x", i/26+1))
		require.True(t, allowed)
	}
	allowed, retry := limiter.allow("one-more")
	assert.False(t, allowed, "a full table refuses a new user instead of growing")
	assert.Equal(t, time.Minute, retry)
	now = now.Add(time.Minute)
	allowed, _ = limiter.allow("one-more")
	assert.True(t, allowed, "expired windows are dropped to make room")
	assert.LessOrEqual(t, len(limiter.windows), maxTrackedUsers)
}

func TestKeyedMutex_SerializesPerKeyAndReleasesEntries(t *testing.T) {
	var locks keyedMutex
	unlockA := locks.lock("a")
	locked := make(chan struct{})
	go func() {
		unlock := locks.lock("a")
		close(locked)
		unlock()
	}()
	other := locks.lock("b")
	other()
	select {
	case <-locked:
		t.Fatal("the second holder of a key must wait")
	case <-time.After(50 * time.Millisecond):
	}
	unlockA()
	select {
	case <-locked:
	case <-time.After(5 * time.Second):
		t.Fatal("the second holder never got the key")
	}
	assert.Eventually(t, func() bool {
		locks.mu.Lock()
		defer locks.mu.Unlock()
		return len(locks.entries) == 0
	}, time.Second, time.Millisecond)
}
