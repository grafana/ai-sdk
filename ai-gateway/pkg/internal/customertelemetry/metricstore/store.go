// Package metricstore serializes updates to opaque customer metric state.
package metricstore

import (
	"context"
	"errors"
	"time"
)

const (
	idleExpiry = 24 * time.Hour
	maxPayload = 1 << 20
)

var (
	// ErrSuspend is a callback result that removes an idle key from List
	// until the next write. It preserves the payload and expiry for dedup.
	ErrSuspend = errors.New("metricstore: suspend publication")
	// ErrCommitUnknown marks a write whose commit may have reached the server.
	ErrCommitUnknown = errors.New("metricstore: commit outcome unknown")
	// ErrTooLarge indicates a replacement larger than 1 MiB.
	ErrTooLarge = errors.New("metricstore: payload exceeds 1 MiB")
	// ErrCapacity indicates that all in-memory slots hold live records.
	ErrCapacity = errors.New("metricstore: capacity exhausted")
)

// Store serializes updates per destination. Use a bounded context. The callback
// runs under lock and must avoid I/O and reentry. It receives UTC time and a
// private copy of the last value, nil if absent or idle for at least 24 hours.
// Returning nil leaves the record and its expiry unchanged. A non-nil slice,
// including an empty one, replaces it. ErrSuspend hides the key until replacement.
// Other callback errors abort the update.
// Wrap ErrCommitUnknown if a write may have committed. Other failures mean rollback.
type Store interface {
	// List returns up to limit publishable, unexpired keys strictly after the cursor in
	// lexicographic order. A nil cursor starts a scan. Recheck under Update.
	List(ctx context.Context, after *[32]byte, limit int) ([][32]byte, error)
	Update(ctx context.Context, key [32]byte, fn func(previous []byte, now time.Time) ([]byte, error)) error
}
