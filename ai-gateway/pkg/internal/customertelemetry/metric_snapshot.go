package customertelemetry

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

var errMetricState = errors.New("customertelemetry: invalid or over-capacity metric state")

// Persist only the Gateway's closed metric profile. In particular, SDK resources,
// exemplars, process identity and credential references never enter the store.
type metricKey struct {
	Name   string
	Labels map[string]string
}

func (k metricKey) attributes() (attribute.Set, error) {
	if k.overflow() {
		return attribute.NewSet(attribute.Bool("otel.metric.overflow", true)), nil
	}
	kvs := make([]attribute.KeyValue, 0, len(k.Labels))
	for key, v := range k.Labels {
		if !slices.Contains(metricAttributes(k.Name), key) {
			return attribute.Set{}, errMetricState
		}
		kv := attribute.String(key, v)
		if key == candidatePosition {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || strconv.FormatInt(n, 10) != v {
				return attribute.Set{}, errMetricState
			}
			kv = attribute.Int64(key, n)
		}
		if !allowedDimension(kv) && !catalogDimension(kv) {
			return attribute.Set{}, errMetricState
		}
		kvs = append(kvs, kv)
	}
	return attribute.NewSet(kvs...), nil
}

func (k metricKey) overflow() bool {
	return len(k.Labels) == 1 && k.Labels["otel.metric.overflow"] == "true"
}

func seriesKey(name string, attrs attribute.Set) (string, error) {
	k := metricKey{Name: name, Labels: make(map[string]string, attrs.Len())}
	for _, kv := range attrs.ToSlice() {
		k.Labels[string(kv.Key)] = kv.Value.String()
	}
	restored, err := k.attributes()
	if err != nil || !restored.Equals(&attrs) {
		return "", errMetricState
	}
	encoded, err := json.Marshal(k)
	return string(encoded), err
}

// Integer preserves counters and token sums without rounding through float64.
// For histograms the count is the sum of their disjoint buckets.
type measurement struct {
	Integer int64
	Seconds float64
	Buckets []uint64
}

type metricSnapshot map[string]measurement

func metricDefinition(name string) (sdkmetric.Stream, []float64) {
	i := sdkmetric.Instrument{Name: name, Scope: instrumentation.Scope{Name: CustomerTraceScope}, Kind: sdkmetric.InstrumentKindCounter}
	if s, ok := catalogCounterView(i); ok {
		return s, nil
	}
	i.Kind = sdkmetric.InstrumentKindHistogram
	s, _ := customerMetricView(i)
	hist, _ := s.Aggregation.(sdkmetric.AggregationExplicitBucketHistogram)
	return s, hist.Boundaries
}

// A bucket count alone cannot distinguish two schemas of the same length.
var currentMetricProfile = metricProfile(metricDefinition)

func metricProfile(definition func(string) (sdkmetric.Stream, []float64)) [32]byte {
	type schema struct {
		Name, Unit, Kind string
		Bounds           []float64
	}
	var layout []schema
	for _, name := range []string{catalogCalls, catalogAttempts, catalogFallbacks, operationDuration, timeToFirstToken, tokenUsage} {
		d, bounds := definition(name)
		kind := "sum.int64"
		if name == tokenUsage {
			kind = "histogram.int64"
		} else if bounds != nil {
			kind = "histogram.float64"
		}
		layout = append(layout, schema{name, d.Unit, kind, bounds})
	}
	data, _ := json.Marshal(layout)
	return sha256.Sum256(data)
}

func bucketTotal(b []uint64) (uint64, error) {
	var total uint64
	for _, v := range b {
		if math.MaxUint64-total < v {
			return 0, errMetricState
		}
		total += v
	}
	return total, nil
}

func captureMetrics(rm *metricdata.ResourceMetrics) (metricSnapshot, error) {
	out := make(metricSnapshot)
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			def, bounds := metricDefinition(m.Name)
			if def.Name == "" {
				return nil, errMetricState
			}
			add := func(attrs attribute.Set, v measurement, count uint64, got []float64) error {
				if v.Integer < 0 || v.Seconds < 0 || math.IsNaN(v.Seconds) || math.IsInf(v.Seconds, 0) ||
					!slices.Equal(got, bounds) || (len(bounds) > 0 && len(v.Buckets) != len(bounds)+1) {
					return errMetricState
				}
				if n, err := bucketTotal(v.Buckets); err != nil || n != count {
					return errMetricState
				}
				key, err := seriesKey(m.Name, attrs)
				if err != nil {
					return err
				}
				if _, exists := out[key]; exists {
					return errMetricState
				}
				v.Buckets = slices.Clone(v.Buckets)
				out[key] = v
				return nil
			}
			switch d := m.Data.(type) {
			case metricdata.Sum[int64]:
				if !d.IsMonotonic || d.Temporality != metricdata.CumulativeTemporality || bounds != nil {
					return nil, errMetricState
				}
				for _, p := range d.DataPoints {
					if err := add(p.Attributes, measurement{Integer: p.Value}, 0, nil); err != nil {
						return nil, err
					}
				}
			case metricdata.Histogram[int64]:
				if m.Name != tokenUsage || d.Temporality != metricdata.CumulativeTemporality {
					return nil, errMetricState
				}
				for _, p := range d.DataPoints {
					if err := add(p.Attributes, measurement{Integer: p.Sum, Buckets: p.BucketCounts}, p.Count, p.Bounds); err != nil {
						return nil, err
					}
				}
			case metricdata.Histogram[float64]:
				if bounds == nil || m.Name == tokenUsage || d.Temporality != metricdata.CumulativeTemporality {
					return nil, errMetricState
				}
				for _, p := range d.DataPoints {
					if err := add(p.Attributes, measurement{Seconds: p.Sum, Buckets: p.BucketCounts}, p.Count, p.Bounds); err != nil {
						return nil, err
					}
				}
			default:
				return nil, errMetricState
			}
		}
	}
	return out, nil
}

func (m measurement) increment(previous measurement) (measurement, error) {
	if m.Integer < previous.Integer || m.Seconds < previous.Seconds || (previous.Buckets != nil && len(previous.Buckets) != len(m.Buckets)) {
		return measurement{}, errMetricState
	}
	m.Integer -= previous.Integer
	m.Seconds -= previous.Seconds
	m.Buckets = slices.Clone(m.Buckets)
	for i, b := range previous.Buckets {
		if m.Buckets[i] < b {
			return measurement{}, errMetricState
		}
		m.Buckets[i] -= b
	}
	return m, nil
}

func (m *measurement) add(d measurement) error {
	if m.Buckets == nil {
		m.Buckets = make([]uint64, len(d.Buckets))
	}
	if len(d.Buckets) != len(m.Buckets) || math.MaxInt64-m.Integer < d.Integer {
		return errMetricState
	}
	m.Integer += d.Integer
	m.Seconds += d.Seconds
	for i, b := range d.Buckets {
		if math.MaxUint64-m.Buckets[i] < b {
			return errMetricState
		}
		m.Buckets[i] += b
	}
	_, err := bucketTotal(m.Buckets)
	return err
}

func renderMetrics(points map[string]*storedMetric, at int64, baseline bool) (*metricdata.ResourceMetrics, error) {
	grouped := map[string]*metricdata.Metrics{}
	scope := metricdata.ScopeMetrics{Scope: instrumentation.Scope{Name: CustomerTraceScope}}
	for raw, p := range points {
		if p == nil {
			return nil, errMetricState
		}
		if baseline && p.Ready {
			continue
		}
		var key metricKey
		if err := json.Unmarshal([]byte(raw), &key); err != nil {
			return nil, errMetricState
		}
		attrs, err := key.attributes()
		if err != nil {
			return nil, err
		}
		def, bounds := metricDefinition(key.Name)
		if def.Name == "" || p.StartMS <= 0 || p.StartMS >= at {
			return nil, errMetricState
		}
		m := grouped[key.Name]
		if m == nil {
			m = &metricdata.Metrics{Name: key.Name, Unit: def.Unit, Description: def.Description}
			grouped[key.Name] = m
		}
		start, ts := time.UnixMilli(p.StartMS), time.UnixMilli(at)
		v := p.Total
		if baseline {
			ts = start
			v = measurement{Buckets: make([]uint64, len(v.Buckets))}
		}
		if bounds == nil {
			sum, _ := m.Data.(metricdata.Sum[int64])
			sum.IsMonotonic = true
			sum.Temporality = metricdata.CumulativeTemporality
			sum.DataPoints = append(sum.DataPoints, metricdata.DataPoint[int64]{Attributes: attrs, StartTime: start, Time: ts, Value: v.Integer})
			m.Data = sum
			continue
		}
		count, err := bucketTotal(v.Buckets)
		if err != nil || len(v.Buckets) != len(bounds)+1 {
			return nil, errMetricState
		}
		if key.Name == tokenUsage {
			appendHistogram(m, attrs, start, ts, bounds, v.Buckets, count, v.Integer)
		} else {
			appendHistogram(m, attrs, start, ts, bounds, v.Buckets, count, v.Seconds)
		}
	}
	for _, m := range grouped {
		scope.Metrics = append(scope.Metrics, *m)
	}
	rm := &metricdata.ResourceMetrics{Resource: resource.NewSchemaless(attribute.String("service.name", "grafana-ai-gateway"))}
	if len(scope.Metrics) > 0 {
		rm.ScopeMetrics = []metricdata.ScopeMetrics{scope}
	}
	return rm, nil
}

func appendHistogram[N int64 | float64](m *metricdata.Metrics, attrs attribute.Set, start, ts time.Time, bounds []float64, buckets []uint64, count uint64, sum N) {
	h, _ := m.Data.(metricdata.Histogram[N])
	h.Temporality = metricdata.CumulativeTemporality
	h.DataPoints = append(h.DataPoints, metricdata.HistogramDataPoint[N]{Attributes: attrs, StartTime: start, Time: ts, Count: count, Sum: sum, Bounds: bounds, BucketCounts: buckets})
	m.Data = h
}
