package customertelemetry

import (
	"context"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

type metricSeries struct {
	scope, name string
	attrs       attribute.Distinct
}

type metricStream struct {
	start, last, pendingZero time.Time
	acknowledged, offset     uint64
	sum                      any
	buckets                  []uint64
}

type metricExporter struct {
	sdkmetric.Exporter
	writerResource *resource.Resource
	streams        map[metricSeries]*metricStream
	lastCollection time.Time
	failed         bool
}

func (e *metricExporter) reusable(now time.Time) bool {
	if e.failed || len(e.streams) == 0 {
		return false
	}
	for _, s := range e.streams {
		if !s.pendingZero.IsZero() || s.acknowledged != s.offset || s.last.UnixMilli() > now.UnixMilli() {
			return false
		}
	}
	return true
}

type metricBatch struct {
	*metricExporter
	counts   map[*metricStream]uint64
	earliest time.Time
}

func (b *metricBatch) observe(key metricSeries, start, end time.Time, count uint64) (*metricStream, time.Time, bool, error) {
	if b.earliest.IsZero() || end.Before(b.earliest) {
		b.earliest = end
	}
	s := b.streams[key]
	if s == nil {
		if b.lastCollection.After(start) {
			start = b.lastCollection
		}
		s = &metricStream{start: start, pendingZero: start.Add(time.Millisecond)}
		b.streams[key] = s
	}
	if _, duplicate := b.counts[s]; duplicate || count < s.acknowledged {
		return nil, time.Time{}, false, errOTLPExport
	}
	b.counts[s] = count
	zero := s.pendingZero
	reset := count == s.acknowledged && count != s.offset
	if reset {
		s.start = s.last
		s.offset = count
	}
	if end.UnixMilli() <= s.last.UnixMilli() {
		end = s.last.Add(time.Millisecond)
	}
	if !zero.IsZero() && end.UnixMilli() <= zero.UnixMilli() {
		end = zero.Add(time.Millisecond)
	}
	s.last = end
	if reset {
		s.pendingZero = end
	}
	return s, zero, reset, nil
}

func projectSum(b *metricBatch, key metricSeries, data metricdata.Sum[int64]) (metricdata.Aggregation, metricdata.Aggregation, bool, error) {
	zeros := metricdata.Sum[int64]{Temporality: data.Temporality, IsMonotonic: true}
	out := zeros
	for _, p := range data.DataPoints {
		key.attrs = p.Attributes.Equivalent()
		if p.Value < 0 {
			return nil, nil, false, errOTLPExport
		}
		s, zero, _, err := b.observe(key, p.StartTime, p.Time, uint64(p.Value))
		if err != nil {
			return nil, nil, false, err
		}
		if !zero.IsZero() {
			zeros.DataPoints = append(zeros.DataPoints, metricdata.DataPoint[int64]{Attributes: p.Attributes, StartTime: s.start, Time: zero})
		}
		p.StartTime, p.Time = s.start, s.last
		p.Value -= int64(s.offset)
		out.DataPoints = append(out.DataPoints, p)
	}
	return zeros, out, len(zeros.DataPoints) > 0, nil
}

func projectHistogram[T int64 | float64](b *metricBatch, key metricSeries, data metricdata.Histogram[T]) (metricdata.Aggregation, metricdata.Aggregation, bool, error) {
	zeros := metricdata.Histogram[T]{Temporality: data.Temporality}
	out := zeros
	for _, p := range data.DataPoints {
		key.attrs = p.Attributes.Equivalent()
		s, zero, reset, err := b.observe(key, p.StartTime, p.Time, p.Count)
		if err != nil {
			return nil, nil, false, err
		}
		if !zero.IsZero() {
			zeros.DataPoints = append(zeros.DataPoints, metricdata.HistogramDataPoint[T]{
				Attributes: p.Attributes, StartTime: s.start, Time: zero, Bounds: p.Bounds, BucketCounts: make([]uint64, len(p.BucketCounts)),
			})
		}
		if reset {
			s.sum = p.Sum
			s.buckets = slices.Clone(p.BucketCounts)
		}
		p.StartTime, p.Time = s.start, s.last
		if s.offset != 0 {
			sum, ok := s.sum.(T)
			if !ok || len(s.buckets) != len(p.BucketCounts) {
				return nil, nil, false, errOTLPExport
			}
			p.Count -= s.offset
			p.Sum -= sum
			p.Min, p.Max = metricdata.Extrema[T]{}, metricdata.Extrema[T]{}
			p.BucketCounts = slices.Clone(p.BucketCounts)
			for i, n := range s.buckets {
				if p.BucketCounts[i] < n {
					return nil, nil, false, errOTLPExport
				}
				p.BucketCounts[i] -= n
			}
		}
		out.DataPoints = append(out.DataPoints, p)
	}
	return zeros, out, len(zeros.DataPoints) > 0, nil
}

func (b *metricBatch) project(scope string, m metricdata.Metrics) (metricdata.Aggregation, metricdata.Aggregation, bool, error) {
	key := metricSeries{scope: scope, name: m.Name}
	switch data := m.Data.(type) {
	case metricdata.Sum[int64]:
		return projectSum(b, key, data)
	case metricdata.Histogram[int64]:
		return projectHistogram(b, key, data)
	case metricdata.Histogram[float64]:
		return projectHistogram(b, key, data)
	default:
		return nil, nil, false, errOTLPExport
	}
}

func (e *metricExporter) Export(ctx context.Context, data *metricdata.ResourceMetrics) error {
	if len(data.ScopeMetrics) == 0 {
		return nil
	}
	err := e.export(ctx, data)
	if err != nil {
		e.failed = true
	}
	return exportError(err)
}

func (e *metricExporter) export(ctx context.Context, data *metricdata.ResourceMetrics) error {
	batch := metricBatch{metricExporter: e, counts: make(map[*metricStream]uint64)}
	initial := metricdata.ResourceMetrics{Resource: e.writerResource}
	current := metricdata.ResourceMetrics{Resource: e.writerResource}
	for _, scope := range data.ScopeMetrics {
		zeros := metricdata.ScopeMetrics{Scope: scope.Scope}
		values := metricdata.ScopeMetrics{Scope: scope.Scope}
		for _, m := range scope.Metrics {
			baseline, value, have, err := batch.project(scope.Scope.Name, m)
			if err != nil {
				return err
			}
			if have {
				m.Data = baseline
				zeros.Metrics = append(zeros.Metrics, m)
			}
			m.Data = value
			values.Metrics = append(values.Metrics, m)
		}
		if len(zeros.Metrics) > 0 {
			initial.ScopeMetrics = append(initial.ScopeMetrics, zeros)
		}
		current.ScopeMetrics = append(current.ScopeMetrics, values)
	}
	if len(initial.ScopeMetrics) > 0 {
		if err := e.Exporter.Export(ctx, &initial); err != nil {
			return err
		}
		for s := range batch.counts {
			if s.pendingZero.Before(s.last) {
				s.pendingZero = time.Time{}
			}
		}
	}
	if err := e.Exporter.Export(ctx, &current); err != nil {
		return err
	}
	for s, count := range batch.counts {
		s.acknowledged = count
		s.pendingZero = time.Time{}
	}
	e.lastCollection = batch.earliest
	return nil
}
