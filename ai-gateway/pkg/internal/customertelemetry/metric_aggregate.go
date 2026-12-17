package customertelemetry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

const (
	aggregateVersion  = 2
	producerRetention = time.Hour
	seriesRetention   = 15 * time.Minute
	pendingRetention  = 24 * time.Hour
	maxProducers      = 1024
	maxFolded         = 128
	// Each export is bounded to 3s. Keep the reservation across network I/O,
	// leaving room for timer jitter on the 30s periodic collection.
	publishSpacing = metricInterval - time.Second
)

type storedMetric struct {
	Total     measurement
	StartMS   int64
	ChangedMS int64
	Ready     bool
	Revision  uint64
	Delivered uint64
	// Only the overflow bucket retains fingerprints. Once full, it
	// conservatively absorbs new combinations until the bucket expires.
	Folded []uint64 `json:",omitempty"`
}

type producerPosition struct {
	Sequence  uint64
	UpdatedMS int64
}

type metricAggregate struct {
	Namespace    string
	Version      int
	Profile      [32]byte
	Series       map[string]*storedMetric
	Producers    map[string]producerPosition
	ReservedMS   int64
	RetryAfterMS int64
}

func loadAggregate(data []byte) (*metricAggregate, error) {
	if data == nil {
		return &metricAggregate{Version: aggregateVersion, Profile: currentMetricProfile, Series: make(map[string]*storedMetric), Producers: make(map[string]producerPosition)}, nil
	}
	var s metricAggregate
	if json.Unmarshal(data, &s) != nil || s.Version != aggregateVersion || s.Profile != currentMetricProfile || s.Series == nil || s.Producers == nil {
		return nil, errMetricState
	}
	return &s, nil
}

func (s *metricAggregate) expire(now int64) error {
	for id, p := range s.Producers {
		if now-p.UpdatedMS >= producerRetention.Milliseconds() {
			delete(s.Producers, id)
		}
	}
	for key, v := range s.Series {
		if v == nil {
			return errMetricState
		}
		retention := seriesRetention
		if v.Revision != v.Delivered {
			retention = pendingRetention
		}
		if now-v.ChangedMS >= retention.Milliseconds() {
			delete(s.Series, key)
		}
	}
	return nil
}

// Retain membership across producer changes and ordinary series expiry.
// A collision only routes another label to overflow. No raw labels are stored.
func (s *metricAggregate) routeSeries(raw string, key metricKey, counts map[string]int, now int64) (string, error) {
	if key.overflow() {
		return raw, nil
	}
	overflow, err := seriesKey(key.Name, attribute.NewSet(attribute.Bool("otel.metric.overflow", true)))
	if err != nil {
		return "", err
	}
	bucket := s.Series[overflow]
	digest := sha256.Sum256([]byte(raw))
	id := binary.BigEndian.Uint64(digest[:8])
	if bucket != nil && (len(bucket.Folded) >= maxFolded || slices.Contains(bucket.Folded, id)) {
		return overflow, nil
	}
	if counts[key.Name] < customerMetricCardinality-1 {
		counts[key.Name]++
		return raw, nil
	}
	if bucket == nil {
		bucket = &storedMetric{StartMS: now - 1}
		s.Series[overflow] = bucket
	}
	bucket.Folded = append(bucket.Folded, id)
	return overflow, nil
}

func (s *metricAggregate) apply(now int64, previous, current metricSnapshot) error {
	counts := map[string]int{}
	for raw := range s.Series {
		var key metricKey
		if json.Unmarshal([]byte(raw), &key) != nil {
			return errMetricState
		}
		if !key.overflow() {
			counts[key.Name]++
		}
	}
	// Match the SDK's overflow bucket across the union of all producers.
	for _, raw := range slices.Sorted(maps.Keys(current)) {
		d, err := current[raw].increment(previous[raw])
		if err != nil {
			return err
		}
		if d.Integer == 0 && d.Seconds == 0 && !slicesHaveIncrements(d.Buckets) {
			continue
		}
		v := s.Series[raw]
		if v == nil {
			var key metricKey
			if json.Unmarshal([]byte(raw), &key) != nil {
				return errMetricState
			}
			raw, err = s.routeSeries(raw, key, counts, now)
			if err != nil {
				return err
			}
			v = s.Series[raw]
			if v == nil {
				v = &storedMetric{StartMS: now - 1}
				s.Series[raw] = v
			}
		}
		if err := v.Total.add(d); err != nil {
			return err
		}
		v.ChangedMS = now
		v.Revision++
	}
	return nil
}

func slicesHaveIncrements(buckets []uint64) bool {
	for _, b := range buckets {
		if b != 0 {
			return true
		}
	}
	return false
}

// One exporter per provider lifetime. The SDK serializes Export and can reuse
// its payload on return, so confirmed and pending snapshots own their data.
type aggregateExporter struct {
	closed    atomic.Bool
	store     metricstore.Store
	key       [32]byte
	gate      *ExportGate
	stack     Stack
	producer  string
	sequence  uint64
	confirmed metricSnapshot
	pending   metricSnapshot
	pendingAt time.Time
}

func newAggregateExporter(store metricstore.Store, target ExportTarget, gate *ExportGate) *aggregateExporter {
	return &aggregateExporter{store: store, key: metricDestinationKey(target), gate: gate, stack: target.Stack, producer: rand.Text()}
}

func metricDestinationKey(target ExportTarget) [32]byte {
	// Credential versions are process-local. Only the verified destination
	// defines the shared stream. Each send still needs live local authority.
	scope := [4]string{target.Stack.Namespace(), string(target.Signal), target.Destination.Endpoint, target.Destination.IngestionIdentity}
	raw, _ := json.Marshal(scope)
	return sha256.Sum256(raw)
}

func (*aggregateExporter) Temporality(k sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(k)
}
func (*aggregateExporter) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}
func (*aggregateExporter) ForceFlush(ctx context.Context) error { return ctx.Err() }
func (e *aggregateExporter) Shutdown(ctx context.Context) error {
	e.closed.Store(true)
	return ctx.Err()
}

func (e *aggregateExporter) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	if e.closed.Load() {
		return sdkmetric.ErrExporterShutdown
	}
	return e.gate.Run(ctx, func(ctx context.Context) error {
		current, err := captureMetrics(rm)
		if err != nil {
			return err
		}
		if e.pending != nil {
			// Never replay an uncertain commit after its deduplication window.
			if time.Since(e.pendingAt) >= producerRetention/2 {
				e.confirmed = e.pending
				e.pending = nil
				e.producer = rand.Text()
				e.sequence = 0
				return errMetricState
			}
			if err := e.commit(ctx); err != nil {
				return err
			}
		}
		// Periodic readers also collect unchanged cumulative values. Do
		// not wake a suspended destination or refresh an idle producer.
		if len(current) == 0 || maps.EqualFunc(e.confirmed, current, func(a, b measurement) bool {
			return a.Integer == b.Integer && a.Seconds == b.Seconds && slices.Equal(a.Buckets, b.Buckets)
		}) {
			return nil
		}
		e.pending = current
		e.pendingAt = time.Now()
		err = e.commit(ctx)
		if err != nil {
			// Definite rollback leaves all observations in the cumulative SDK.
			if !errors.Is(err, metricstore.ErrCommitUnknown) {
				e.pending = nil
			}
			return err
		}
		return nil
	})
}

// Keep the same sequence number and immutable contribution on ambiguous
// commits. An acknowledged commit advances the baseline even if OTLP fails.
func (e *aggregateExporter) commit(ctx context.Context) error {
	seq := e.sequence + 1
	err := e.store.Update(ctx, e.key, func(data []byte, clock time.Time) ([]byte, error) {
		s, err := loadAggregate(data)
		if err != nil {
			return nil, err
		}
		now := clock.UnixMilli()
		if err := s.expire(now); err != nil {
			return nil, err
		}
		if data != nil && s.Namespace != e.stack.Namespace() {
			return nil, errMetricState
		}
		s.Namespace = e.stack.Namespace()
		pos, exists := s.Producers[e.producer]
		if exists && pos.Sequence == seq {
			return nil, nil
		}
		if (exists && pos.Sequence != e.sequence) || (!exists && len(s.Producers) >= maxProducers) {
			return nil, errMetricState
		}
		if err := s.apply(now, e.confirmed, e.pending); err != nil {
			return nil, err
		}
		s.Producers[e.producer] = producerPosition{Sequence: seq, UpdatedMS: now}
		return json.Marshal(s)
	})
	if err != nil {
		return err
	}
	e.sequence = seq
	e.confirmed, e.pending = e.pending, nil
	return nil
}
