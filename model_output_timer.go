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
	t.deadline = time.Now().Add(timeout)
	if t.timer == nil {
		t.timer = time.AfterFunc(timeout, t.expire)
	} else {
		t.timer.Reset(timeout)
	}
}

func (t *modelOutputTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.deadline = time.Time{}
	if t.timer != nil {
		t.timer.Stop()
	}
}

func (t *modelOutputTimer) expire() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.deadline.IsZero() && !time.Now().Before(t.deadline) {
		t.deadline = time.Time{}
		t.cancel()
	}
}
