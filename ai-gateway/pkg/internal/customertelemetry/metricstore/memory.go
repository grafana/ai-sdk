package metricstore

import (
	"bytes"
	"context"
	"slices"
	"time"
)

// Memory holds single-process state until expiry or restart. All keys share
// one lock. Waiting for it is cancelable.
type Memory struct {
	lock     chan struct{}
	capacity int
	records  map[[32]byte]record
	now      func() time.Time
}

type record struct {
	payload   []byte
	updatedAt time.Time
	suspended bool
}

// NewMemory limits the number of live destinations. Nonpositive capacity
// rejects all writes.
func NewMemory(capacity int) *Memory {
	return &Memory{
		lock:     make(chan struct{}, 1),
		capacity: capacity,
		records:  make(map[[32]byte]record),
		now:      time.Now,
	}
}

// Update applies fn atomically, reclaiming expired slots on demand.
func (m *Memory) Update(ctx context.Context, key [32]byte, fn func([]byte, time.Time) ([]byte, error)) error {
	select {
	case m.lock <- struct{}{}:
		defer func() { <-m.lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	now := m.now().UTC()
	r, exists := m.records[key]
	var previous []byte
	if exists && now.Sub(r.updatedAt) < idleExpiry {
		previous = bytes.Clone(r.payload)
	}
	next, err := fn(previous, now)
	if err == ErrSuspend {
		if ctx.Err() == nil && previous != nil {
			r.suspended = true
			m.records[key] = r
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil || next == nil {
		return err
	}
	if len(next) > maxPayload {
		return ErrTooLarge
	}
	if !exists && len(m.records) >= m.capacity {
		for k, entry := range m.records {
			if now.Sub(entry.updatedAt) >= idleExpiry {
				delete(m.records, k)
			}
		}
		if len(m.records) >= m.capacity {
			return ErrCapacity
		}
	}
	m.records[key] = record{payload: bytes.Clone(next), updatedAt: m.now().UTC()}
	return nil
}

// List is bounded by the configured single-process destination capacity.
func (m *Memory) List(ctx context.Context, after *[32]byte, limit int) ([][32]byte, error) {
	if limit <= 0 {
		return nil, ErrCapacity
	}
	select {
	case m.lock <- struct{}{}:
		defer func() { <-m.lock }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	now := m.now()
	var keys [][32]byte
	for key, r := range m.records {
		if !r.suspended && (after == nil || bytes.Compare(key[:], after[:]) > 0) && now.Sub(r.updatedAt) < idleExpiry {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })
	return keys[:min(limit, len(keys))], ctx.Err()
}
