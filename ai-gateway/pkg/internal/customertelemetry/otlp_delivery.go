package customertelemetry

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

// OTLPDeliveryOptions supplies host-owned destinations, settings read authority,
// and the independently loaded startup write credential.
type OTLPDeliveryOptions struct {
	// MetricStore opts an isolated deployment into the single-writer experiment.
	// Every provider for one destination must share the same store. The caller
	// owns its lifecycle. Nil preserves the existing direct OTLP exporter.
	MetricStore metricstore.Store
	// MetricShards sets the stable number of MySQL publisher shards (zero defaults to eight).
	MetricShards    int
	Settings        AgentO11ySettingsOptions
	WriteCredential *WriteCredential
	Roots           *x509.CertPool
	Logger          *slog.Logger
	// OwnerLookup is optional Cloud account-name enrichment for generations.
	OwnerLookup *codingagentkeys.OwnerLookup
	// ObserveOmission receives a fixed signal (or "all" for lookup) and reason.
	ObserveOmission func(signal, reason string)
}

// OTLPDelivery owns the controller and the trace and metric pipelines it leases.
type OTLPDelivery struct {
	Generations     *Delivery[TracePipeline]
	Traces          *Delivery[TracePipeline]
	Metrics         *Delivery[MetricPipeline]
	observeOmission func(signal, reason string)
	controller      *Controller
	settings        *AgentO11ySettings
	publisherDone   <-chan struct{}
}

// NewOTLPDelivery creates a cold recording controller. A configured store
// also starts a publisher that can discover metrics left by retired providers.
func NewOTLPDelivery(options OTLPDeliveryOptions) (*OTLPDelivery, error) {
	if db, ok := options.MetricStore.(*metricstore.MySQL); ok {
		configured, err := db.WithShards(options.MetricShards)
		if err != nil {
			return nil, err
		}
		options.MetricStore = configured
	} else if options.MetricShards != 0 {
		return nil, metricstore.ErrShardCount
	}
	settings := options.Settings
	if options.WriteCredential == nil || options.WriteCredential.token == "" || options.Logger == nil {
		return nil, ErrOTLPOptions
	}
	for signal := range settings.AllowedOrigins {
		if otlpPath(signal) == "" {
			return nil, ErrOTLPOptions
		}
	}
	settings.ResolveReference = options.WriteCredential.Reference
	resolver, err := newAgentO11ySettings(settings, true)
	if err != nil {
		return nil, err
	}
	factories := otlpFactories{metricStore: options.MetricStore, credential: options.WriteCredential, allowed: resolver.allowed, logger: options.Logger, now: time.Now, owners: options.OwnerLookup}
	if options.Roots != nil {
		factories.roots = options.Roots.Clone()
	}
	optionsPool := PoolOptions{
		MaxResources: 64, BuildTimeout: time.Second, RetryInterval: 5 * time.Second,
		ExportTimeout: otlpExportTimeout, IdleRetention: 5 * time.Minute,
		MaintenanceInterval: time.Second, ShutdownTimeout: time.Second,
	}
	poolTraces, err := NewPool(factories.traces, optionsPool)
	if err != nil {
		resolver.closeIdleConnections()
		return nil, err
	}
	poolMetrics, err := NewPool(factories.metrics, optionsPool)
	if err != nil {
		closeOTLPComposition(resolver, poolTraces.Close)
		return nil, err
	}
	poolGenerations, err := NewPool(factories.traces, optionsPool)
	if err != nil {
		closeOTLPComposition(resolver, poolTraces.Close, poolMetrics.Close)
		return nil, err
	}
	generations := &Delivery[TracePipeline]{signal: SignalGenerations, pool: poolGenerations}
	traces := &Delivery[TracePipeline]{signal: SignalTraces, pool: poolTraces}
	metrics := &Delivery[MetricPipeline]{signal: SignalMetrics, pool: poolMetrics}
	cache := CacheOptions{
		MaxEntries: 64, LookupTimeout: settings.Timeout, InferenceHeadroom: time.Second,
		RefreshInterval: 30 * time.Second, RetryInterval: 5 * time.Second,
		IdleRetention: 5 * time.Minute, MaintenanceInterval: time.Second,
	}
	controller, err := NewSnapshotController(otlpSettingsSource{resolver, options.Logger}, cache, generations, traces, metrics)
	if err != nil {
		closeOTLPComposition(resolver, poolTraces.Close, poolMetrics.Close, poolGenerations.Close)
		return nil, err
	}
	d := &OTLPDelivery{Generations: generations, Traces: traces, Metrics: metrics, controller: controller, settings: resolver, observeOmission: options.ObserveOmission}
	if options.MetricStore != nil {
		publisher := &metricPublisher{controller: controller, factories: factories}
		done := make(chan struct{})
		d.publisherDone = done
		go func() { defer close(done); publisher.run(controller.cache.ctx) }()
	}
	return d, nil
}

type otlpSettingsSource struct {
	resolver *AgentO11ySettings
	logger   *slog.Logger
}

func (s otlpSettingsSource) ResolveSnapshots(ctx context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
	destinations, policy, err := s.resolver.ResolveSnapshots(ctx, stack, now)
	if err != nil {
		s.logger.Warn("customer telemetry settings unavailable", "outcome", classifyLookup(err))
	}
	return destinations, policy, err
}

func closeOTLPComposition(settings *AgentO11ySettings, closePools ...func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, closePool := range closePools {
		_ = closePool(ctx)
	}
	settings.closeIdleConnections()
}

// Close revokes publication and shuts down the owned customer pipelines.
func (d *OTLPDelivery) Close(ctx context.Context) error {
	if d == nil {
		return nil
	}
	defer d.settings.closeIdleConnections()
	if d.publisherDone == nil {
		return d.controller.Close(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, d.controller.timeout)
	defer cancel()
	err := d.controller.Close(ctx)
	select {
	case <-d.publisherDone:
		return err
	case <-ctx.Done():
		return errors.Join(err, ctx.Err())
	}
}
