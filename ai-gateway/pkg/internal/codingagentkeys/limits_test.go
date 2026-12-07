package codingagentkeys

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
		now = now.Add(time.Millisecond)
		allowed, _ := limiter.allow("user-" + strconv.Itoa(i))
		require.True(t, allowed)
	}
	allowed, _ := limiter.allow("one-more")
	assert.True(t, allowed, "a full table forgets the oldest user instead of refusing a new one")
	assert.Len(t, limiter.windows, maxTrackedUsers)
	assert.NotContains(t, limiter.windows, "user-0", "the oldest window is the one forgotten")
	assert.Contains(t, limiter.windows, "user-1")
	now = now.Add(time.Minute)
	allowed, _ = limiter.allow("another")
	assert.True(t, allowed)
	assert.Equal(t, 1, len(limiter.windows), "expired windows are dropped first")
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
