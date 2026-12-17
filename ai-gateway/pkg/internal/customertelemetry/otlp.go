package customertelemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	otlpExportTimeout         = 3 * time.Second
	otlpRetryInterval         = 200 * time.Millisecond
	otlpRetryMaximum          = time.Second
	otlpRetryBudget           = 2 * time.Second
	otlpAuthBackoff           = time.Minute
	otlpMaxRequest            = 1 << 20
	otlpMaxResponse           = 64 << 10
	customerMetricCardinality = 32
	traceQueueSize            = 256
	traceBatchSize            = 64
	traceBatchDelay           = 2 * time.Second
	metricInterval            = 30 * time.Second
)

// ErrOTLPOptions indicates invalid delivery configuration.
var ErrOTLPOptions = errors.New("customertelemetry: invalid OTLP options")

var (
	errOTLPRejected = errors.New("customertelemetry: OTLP credentials rejected")
	errOTLPExport   = errors.New("customertelemetry: OTLP export failed")
)

// TracePipeline exposes an owned pipeline for recording and bounded flushing.
type TracePipeline struct {
	trace.TracerProvider
	flush func(context.Context) error
}

// ForceFlush waits for queued spans within the caller's context and SDK limits.
func (p TracePipeline) ForceFlush(ctx context.Context) error { return p.flush(ctx) }

// MetricPipeline exposes an owned pipeline for recording and bounded flushing.
type MetricPipeline struct {
	catalog catalogCounters
	metric.MeterProvider
	flush func(context.Context) error
}

// ForceFlush collects and exports measurements within the supplied context.
func (p MetricPipeline) ForceFlush(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, otlpExportTimeout)
	defer cancel()
	return p.flush(ctx)
}

type otlpFactories struct {
	metricStore metricstore.Store
	credential  *WriteCredential
	roots       *x509.CertPool
	allowed     map[Signal]map[string]bool
	logger      *slog.Logger
	now         func() time.Time
	owners      *codingagentkeys.OwnerLookup
}

func otlpPath(signal Signal) string {
	switch signal {
	case SignalTraces, SignalGenerations:
		return "/otlp/v1/traces"
	case SignalMetrics:
		return "/otlp/v1/metrics"
	default:
		return ""
	}
}

func (f otlpFactories) validateTarget(ctx context.Context, signal Signal, target ExportTarget, gate *ExportGate) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	destination := target.Destination
	path := otlpPath(signal)
	rawOrigin, found := strings.CutSuffix(destination.Endpoint, path)
	origin, valid := httpsOrigin(rawOrigin)
	instance := strings.TrimPrefix(target.Stack.Namespace(), "stacks-")
	id, err := strconv.ParseUint(instance, 10, 64)
	if err != nil || id == 0 || target.Stack.Namespace() != "stacks-"+strconv.FormatUint(id, 10) ||
		destination.IngestionIdentity != instance || target.Signal != signal || path == "" ||
		!found || !valid || origin+path != destination.Endpoint || !f.allowed[signal][origin] ||
		gate == nil || gate.endpoint != destination.Endpoint ||
		f.credential == nil || f.credential.token == "" || destination.Credential != f.credential.reference(signal) {
		return "", ErrExportTarget
	}
	return instance, nil
}

func (f otlpFactories) client(ctx context.Context, signal Signal, target ExportTarget, gate *ExportGate) (*http.Client, *http.Transport, error) {
	instance, err := f.validateTarget(ctx, signal, target, gate)
	if err != nil {
		return nil, nil, err
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: f.roots}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: otlpExportTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     tlsConfig,
		TLSHandshakeTimeout: otlpExportTimeout,
		ForceAttemptHTTP2:   true,
		MaxConnsPerHost:     1,
		MaxIdleConns:        1,
		IdleConnTimeout:     30 * time.Second,
	}
	auth := &otlpAuthTransport{next: transport, username: instance, credential: f.credential, signal: signal, logger: f.logger, now: f.now}
	if lease, ok := f.metricStore.(*metricstore.LeasedStore); ok && signal == SignalMetrics {
		key := metricDestinationKey(target)
		auth.checkLease = func(ctx context.Context) error { return lease.Check(ctx, key, otlpExportTimeout) }
	}
	client, err := gate.HTTPClient(auth)
	if err != nil {
		return nil, nil, err
	}
	client.Timeout = otlpExportTimeout
	return client, transport, nil
}

type otlpAuthTransport struct {
	next       *http.Transport
	username   string
	credential *WriteCredential
	signal     Signal
	logger     *slog.Logger
	now        func() time.Time
	retryAt    atomic.Int64
	checkLease func(context.Context) error
}

func (t *otlpAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	retryAt := t.retryAt.Load()
	if t.now().UnixNano() < retryAt {
		return nil, errOTLPRejected
	}
	if t.checkLease != nil {
		if err := t.checkLease(request.Context()); err != nil {
			return nil, err
		}
	}
	req := request.Clone(request.Context())
	req.Header = http.Header{"Content-Type": {"application/x-protobuf"}}
	req.SetBasicAuth(t.username, t.credential.token)
	response, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		if t.retryAt.CompareAndSwap(retryAt, t.now().Add(otlpAuthBackoff).UnixNano()) {
			t.logger.Warn("customer telemetry write rejected", "stack_id", t.username, "signal", t.signal, "status", response.StatusCode)
		}
		_ = response.Body.Close()
		return nil, errOTLPRejected
	}
	return response, nil
}

func exportError(err error) error {
	switch {
	case err == nil, errors.Is(err, ErrExportDenied), errors.Is(err, errOTLPRejected):
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return errOTLPExport
	}
}

type safeTraceExporter struct{ sdktrace.SpanExporter }

func (e safeTraceExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	return exportError(e.SpanExporter.ExportSpans(ctx, spans))
}

type safeMetricExporter struct {
	sdkmetric.Exporter
}

func (e safeMetricExporter) Export(ctx context.Context, data *metricdata.ResourceMetrics) error {
	if len(data.ScopeMetrics) == 0 {
		return nil
	}
	// The metric SDK merges process environment attributes into its resource.
	projected := *data
	projected.Resource = resource.Empty()
	return exportError(e.Exporter.Export(ctx, &projected))
}

func (f otlpFactories) traces(ctx context.Context, target ExportTarget, gate *ExportGate) (Resource[TracePipeline], error) {
	if target.Signal != SignalTraces && target.Signal != SignalGenerations {
		return Resource[TracePipeline]{}, ErrExportTarget
	}
	client, transport, err := f.client(ctx, target.Signal, target, gate)
	if err != nil {
		return Resource[TracePipeline]{}, err
	}
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(target.Destination.Endpoint),
		otlptracehttp.WithHTTPClient(client), otlptracehttp.WithCompression(otlptracehttp.NoCompression),
		otlptracehttp.WithTimeout(otlpExportTimeout), otlptracehttp.WithMaxRequestSize(otlpMaxRequest),
		otlptracehttp.WithMaxResponseSize(otlpMaxResponse),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: true, InitialInterval: otlpRetryInterval, MaxInterval: otlpRetryMaximum, MaxElapsedTime: otlpRetryBudget}),
	)
	if err != nil {
		transport.CloseIdleConnections()
		return Resource[TracePipeline]{}, ErrBuild
	}
	var projected sdktrace.SpanExporter = safeTraceExporter{exporter}
	batchTimeout := otlpExportTimeout
	if target.Signal == SignalGenerations && f.owners != nil {
		projected = generationExporter{SpanExporter: projected, namespace: target.Stack.Namespace(), owners: f.owners, gate: gate}
		batchTimeout += ownerLookupBudget
	}
	batch := sdktrace.NewBatchSpanProcessor(projected,
		sdktrace.WithMaxQueueSize(traceQueueSize), sdktrace.WithMaxExportBatchSize(traceBatchSize),
		sdktrace.WithBatchTimeout(traceBatchDelay), sdktrace.WithExportTimeout(batchTimeout))
	attributeLimit := 16
	var processor sdktrace.SpanProcessor = customerSpanProcessor{batch}
	if target.Signal == SignalGenerations {
		processor = generationSpanProcessor{batch}
		attributeLimit = 64
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.Empty()), sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithRawSpanLimits(sdktrace.SpanLimits{AttributeCountLimit: attributeLimit, AttributeValueLengthLimit: 96}),
		sdktrace.WithSpanProcessor(processor))
	return Resource[TracePipeline]{
		Value: TracePipeline{TracerProvider: provider, flush: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, batchTimeout)
			defer cancel()
			return provider.ForceFlush(ctx)
		}},
		Shutdown: func(ctx context.Context) error {
			defer transport.CloseIdleConnections()
			return provider.Shutdown(ctx)
		},
	}, ctx.Err()
}

func (f otlpFactories) metricClient(ctx context.Context, target ExportTarget, gate *ExportGate) (sdkmetric.Exporter, *http.Transport, error) {
	client, transport, err := f.client(ctx, SignalMetrics, target, gate)
	if err != nil {
		return nil, nil, err
	}
	exporter, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpointURL(target.Destination.Endpoint),
		otlpmetrichttp.WithHTTPClient(client), otlpmetrichttp.WithCompression(otlpmetrichttp.NoCompression),
		otlpmetrichttp.WithTimeout(otlpExportTimeout), otlpmetrichttp.WithMaxRequestSize(otlpMaxRequest),
		otlpmetrichttp.WithMaxResponseSize(otlpMaxResponse),
		otlpmetrichttp.WithTemporalitySelector(sdkmetric.DefaultTemporalitySelector),
		otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{Enabled: true, InitialInterval: otlpRetryInterval, MaxInterval: otlpRetryMaximum, MaxElapsedTime: otlpRetryBudget}),
	)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, nil, ErrBuild
	}
	return exporter, transport, nil
}

func (f otlpFactories) metrics(ctx context.Context, target ExportTarget, gate *ExportGate) (Resource[MetricPipeline], error) {
	var sink sdkmetric.Exporter
	var transport *http.Transport
	options := []sdkmetric.PeriodicReaderOption{sdkmetric.WithInterval(metricInterval), sdkmetric.WithTimeout(otlpExportTimeout)}
	if f.metricStore != nil {
		if _, err := f.validateTarget(ctx, SignalMetrics, target, gate); err != nil {
			return Resource[MetricPipeline]{}, err
		}
		// A cumulative baseline covers the entire collection. Ambient batching
		// would replace it with a partial snapshot on every Export call.
		options = append(options, sdkmetric.WithMaxExportBatchSize(math.MaxInt))
		sink = newAggregateExporter(f.metricStore, target, gate)
	} else {
		var err error
		sink, transport, err = f.metricClient(ctx, target, gate)
		if err != nil {
			return Resource[MetricPipeline]{}, err
		}
	}
	reader := sdkmetric.NewPeriodicReader(safeMetricExporter{Exporter: sink}, options...)
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(resource.Empty()), sdkmetric.WithReader(reader),
		sdkmetric.WithView(customerMetricView), sdkmetric.WithCardinalityLimit(customerMetricCardinality),
		sdkmetric.WithExemplarFilter(exemplar.AlwaysOffFilter))
	counters, err := newCatalogCounters(provider.Meter(CustomerTraceScope))
	if err != nil {
		_ = provider.Shutdown(ctx)
		if transport != nil {
			transport.CloseIdleConnections()
		}
		return Resource[MetricPipeline]{}, ErrBuild
	}
	return Resource[MetricPipeline]{
		Value: MetricPipeline{catalog: counters, MeterProvider: customerMeterProvider{provider}, flush: provider.ForceFlush},
		Shutdown: func(ctx context.Context) error {
			if transport != nil {
				defer transport.CloseIdleConnections()
			}
			err := provider.Shutdown(ctx)
			if errors.Is(err, errOTLPExport) || errors.Is(err, context.DeadlineExceeded) ||
				errors.Is(err, context.Canceled) || errors.Is(err, sdkmetric.ErrReaderShutdown) {
				return nil
			}
			return err
		},
	}, ctx.Err()
}
