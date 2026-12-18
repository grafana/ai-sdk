package customertelemetry

import (
	"context"
	"encoding/json"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

type metricPublication struct {
	store metricstore.Store
	key   [32]byte
}

// Claim the snapshot before resolving credentials. Contenders and expired
// destinations do no network work beyond this transaction.
func (e metricPublication) reserve(ctx context.Context) (*metricAggregate, error) {
	var snapshot *metricAggregate
	err := e.store.Update(ctx, e.key, func(data []byte, clock time.Time) ([]byte, error) {
		if data == nil {
			return nil, nil
		}
		s, err := loadAggregate(data)
		if err != nil {
			return nil, err
		}
		now := clock.UnixMilli()
		if now < s.RetryAfterMS || now-s.ReservedMS < publishSpacing.Milliseconds() {
			return nil, nil
		}
		if err := s.expire(now); err != nil {
			return nil, err
		}
		if len(s.Series) == 0 {
			return nil, metricstore.ErrSuspend
		}
		s.ReservedMS = now
		for _, v := range s.Series {
			if !v.Ready {
				v.StartMS = now - 1
			}
		}
		snapshot = s
		return json.Marshal(s)
	})
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (e metricPublication) publish(ctx context.Context, gate *ExportGate, exporter sdkmetric.Exporter, s *metricAggregate) error {
	zero, err := renderMetrics(s.Series, s.ReservedMS, true)
	if err != nil {
		return err
	}
	if len(zero.ScopeMetrics) > 0 {
		if err := gate.Run(ctx, func(send context.Context) error { return exporter.Export(send, zero) }); err != nil {
			return err
		}
		if err := e.acknowledge(ctx, s, true); err != nil {
			return err
		}
	}
	values, err := renderMetrics(s.Series, s.ReservedMS, false)
	if err != nil {
		return err
	}
	if err := gate.Run(ctx, func(send context.Context) error { return exporter.Export(send, values) }); err != nil {
		return err
	}
	for _, p := range s.Series {
		if p.Delivered != p.Revision {
			return e.acknowledge(ctx, s, false)
		}
	}
	return nil
}

// A producer can commit while the publisher is sending. Acknowledge only
// the exact revision sent, leaving any newer revision pending.
func (e metricPublication) acknowledge(ctx context.Context, s *metricAggregate, baseline bool) error {
	ctx, cancel := context.WithTimeout(ctx, otlpExportTimeout)
	defer cancel()
	return e.store.Update(ctx, e.key, func(data []byte, _ time.Time) ([]byte, error) {
		live, err := loadAggregate(data)
		if err != nil || live.ReservedMS != s.ReservedMS {
			return nil, errMetricState
		}
		for raw, p := range s.Series {
			v := live.Series[raw]
			if v == nil || v.StartMS != p.StartMS {
				return nil, errMetricState
			}
			if baseline {
				v.Ready = true
			} else if p.Revision != v.Delivered {
				if v.Revision == p.Revision {
					v.ChangedMS = s.ReservedMS
				}
				v.Delivered = p.Revision
			}
		}
		return json.Marshal(live)
	})
}

// Transport instances live for just one send. Share the auth rejection
// backoff across cycles, including after publisher takeover.
func (e metricPublication) backoff(ctx context.Context, reservation int64) error {
	ctx, cancel := context.WithTimeout(ctx, otlpExportTimeout)
	defer cancel()
	return e.store.Update(ctx, e.key, func(data []byte, now time.Time) ([]byte, error) {
		live, err := loadAggregate(data)
		if err != nil || live.ReservedMS != reservation {
			return nil, errMetricState
		}
		live.RetryAfterMS = now.Add(otlpAuthBackoff).UnixMilli()
		return json.Marshal(live)
	})
}
