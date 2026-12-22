package customertelemetry

import (
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

const metricWriterRetention = 12 * time.Hour

type idleMetricWriter struct {
	target ExportTarget
	id     uuid.UUID
	closed time.Time
}

type metricWriters struct {
	mu    sync.Mutex
	limit int
	idle  []idleMetricWriter
}

func (w *metricWriters) take(target ExportTarget, now time.Time) (uuid.UUID, error) {
	if w != nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		for i, v := range w.idle {
			if v.target.Stack != target.Stack {
				continue
			}
			w.idle = slices.Delete(w.idle, i, i+1)
			if v.target == target && now.UnixMilli() > v.closed.UnixMilli() && now.Sub(v.closed) < metricWriterRetention {
				return v.id, nil
			}
			break
		}
	}
	return uuid.NewRandom()
}

func (w *metricWriters) release(target ExportTarget, id uuid.UUID, now time.Time) {
	if w == nil || w.limit < 1 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.idle = slices.DeleteFunc(w.idle, func(v idleMetricWriter) bool {
		return v.target.Stack == target.Stack || now.Sub(v.closed) >= metricWriterRetention
	})
	if len(w.idle) == w.limit {
		w.idle = slices.Delete(w.idle, 0, 1)
	}
	w.idle = append(w.idle, idleMetricWriter{target, id, now})
}
