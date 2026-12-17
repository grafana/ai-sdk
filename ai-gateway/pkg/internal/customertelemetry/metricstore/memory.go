package metricstore

import (
	"bytes"
	"context"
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
