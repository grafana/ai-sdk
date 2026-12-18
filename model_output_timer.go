package aisdk

import (
	"context"
	"sync"
	"time"
)

type modelOutputTimer struct {
	cancel   context.CancelFunc
	mu       sync.Mutex
	timer    *time.Timer
	deadline time.Time
}

func (t *modelOutputTimer) reset(timeout time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.expireIfDueLocked(now) {
		return
	}
	if timeout <= 0 {
		t.disarmLocked()
		return
	}
	t.deadline = now.Add(timeout)
	if t.timer == nil {
		t.timer = time.AfterFunc(timeout, t.expire)
	} else {
		t.timer.Reset(timeout)
	}
}

func (t *modelOutputTimer) pause() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.deadline.IsZero() || t.expireIfDueLocked(now) {
		return 0
	}
	remaining := t.deadline.Sub(now)
	t.disarmLocked()
	return remaining
}

func (t *modelOutputTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.disarmLocked()
}

func (t *modelOutputTimer) disarmLocked() {
	t.deadline = time.Time{}
	if t.timer != nil {
		t.timer.Stop()
	}
}

func (t *modelOutputTimer) expire() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.expireIfDueLocked(time.Now())
}

func (t *modelOutputTimer) expireIfDueLocked(now time.Time) bool {
	if t.deadline.IsZero() || now.Before(t.deadline) {
		return false
	}
	t.disarmLocked()
	t.cancel()
	return true
}
