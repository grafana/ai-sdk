package codingagentkeys

import (
	"sync"
	"time"
)

// Limits are the named caps on key issuance.
type Limits struct {
	// MaxKeysPerAgent caps the live keys of one user for one agent, which is
	// the tokens of one service account that have neither expired nor been
	// revoked.
	MaxKeysPerAgent int
	// MaxCreationsPerWindow caps the creations one user may attempt in one
	// window, per Gateway process.
	MaxCreationsPerWindow int
	// CreationWindow is the window of MaxCreationsPerWindow.
	CreationWindow time.Duration
	// MaxExpiry is the longest expiry a user may choose. No expiry stays
	// allowed.
	MaxExpiry time.Duration
}

// DefaultLimits are the limits the Gateway applies.
var DefaultLimits = Limits{
	MaxKeysPerAgent:       5,
	MaxCreationsPerWindow: 10,
	CreationWindow:        time.Hour,
	MaxExpiry:             365 * 24 * time.Hour,
}

// MaxExpiryDays returns the longest expiry in whole days.
func (l Limits) MaxExpiryDays() int { return int(l.MaxExpiry / day) }

const day = 24 * time.Hour

// maxTrackedUsers bounds the users a rate limiter remembers; expired windows
// are dropped first, then the oldest.
const maxTrackedUsers = 10000

type creationWindow struct {
	start time.Time
	count int
}

// creationLimiter counts creation attempts per user in fixed windows.
type creationLimiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	windows map[string]creationWindow
}

func newCreationLimiter(limits Limits, now func() time.Time) *creationLimiter {
	return &creationLimiter{limit: limits.MaxCreationsPerWindow, window: limits.CreationWindow, now: now, windows: map[string]creationWindow{}}
}

// allow records one attempt for key and reports whether it is within the
// limit, or else how long until the window ends.
func (l *creationLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	current, tracked := l.windows[key]
	if !tracked || !now.Before(current.start.Add(l.window)) {
		if !tracked && len(l.windows) >= maxTrackedUsers {
			l.dropExpired(now)
		}
		if !tracked && len(l.windows) >= maxTrackedUsers {
			l.dropOldest()
		}
		l.windows[key] = creationWindow{start: now, count: 1}
		return true, 0
	}
	if current.count >= l.limit {
		return false, current.start.Add(l.window).Sub(now)
	}
	current.count++
	l.windows[key] = current
	return true, 0
}

// dropOldest forgets the user whose window started first, so that a full table
// never refuses another user's creation.
func (l *creationLimiter) dropOldest() {
	var oldest string
	var started time.Time
	for key, window := range l.windows {
		if oldest == "" || window.start.Before(started) {
			oldest, started = key, window.start
		}
	}
	delete(l.windows, oldest)
}

func (l *creationLimiter) dropExpired(now time.Time) {
	for key, window := range l.windows {
		if !now.Before(window.start.Add(l.window)) {
			delete(l.windows, key)
		}
	}
}

// keyedMutex serializes work per key.
type keyedMutex struct {
	mu      sync.Mutex
	entries map[string]*keyedEntry
}

type keyedEntry struct {
	lock sync.Mutex
	refs int
}

func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.entries == nil {
		k.entries = map[string]*keyedEntry{}
	}
	entry := k.entries[key]
	if entry == nil {
		entry = &keyedEntry{}
		k.entries[key] = entry
	}
	entry.refs++
	k.mu.Unlock()
	entry.lock.Lock()
	return func() {
		entry.lock.Unlock()
		k.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(k.entries, key)
		}
		k.mu.Unlock()
	}
}
