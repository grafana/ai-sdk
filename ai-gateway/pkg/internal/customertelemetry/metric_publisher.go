package customertelemetry

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

const metricPageSize = 64

type metricPublisher struct {
	controller *Controller
	factories  otlpFactories
	after      *[32]byte
}

func (p *metricPublisher) run(ctx context.Context) {
	var member *metricstore.Publisher
	if mysql, ok := p.factories.metricStore.(*metricstore.MySQL); ok {
		member = mysql.NewPublisher()
	}
	var registered bool
	defer func() {
		if !registered {
			return
		}
		release, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := member.Release(release); err != nil {
			p.factories.logger.Warn("customer metric lease release failed")
		}
	}()
	ticker := time.NewTicker(metricInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cycle, cancel := context.WithTimeout(ctx, metricInterval)
			worker := *p
			if member != nil {
				renew, stop := context.WithTimeout(cycle, otlpExportTimeout)
				leased, err := member.Renew(renew)
				stop()
				if err != nil {
					cancel()
					if ctx.Err() == nil {
						p.factories.logger.Warn("customer metric shard renewal failed", "count_mismatch", errors.Is(err, metricstore.ErrShardCount))
					}
					continue
				}
				registered = true
				worker.factories.metricStore = leased
			}
			worker.scan(cycle)
			p.after = worker.after
			cancel()
		}
	}
}

// Resume after the last dispatched destination when a cycle exhausts its
// budget. Only keys are paged and at most four payloads are in flight.
func (p *metricPublisher) scan(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	for ctx.Err() == nil {
		read, cancel := context.WithTimeout(ctx, otlpExportTimeout)
		keys, err := p.factories.metricStore.List(read, p.after, metricPageSize)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				p.factories.logger.Warn("customer metric scan failed")
			}
			return
		}
		for _, key := range keys {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			p.after = &key
			wg.Go(func() {
				defer func() { <-slots }()
				if err := p.send(ctx, key); err != nil && ctx.Err() == nil {
					p.factories.logger.Warn("customer metric publication failed")
				}
			})
		}
		if len(keys) < metricPageSize {
			p.after = nil
			return
		}
	}
}

func (p *metricPublisher) send(ctx context.Context, key [32]byte) error {
	// Discovery, the baseline and the cumulative export must not compete
	// for one HTTP timeout. The scan cycle still bounds all work.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	setup, stop := context.WithTimeout(ctx, otlpExportTimeout)
	defer stop()
	publication := metricPublication{store: p.factories.metricStore, key: key}
	snapshot, err := publication.reserve(setup)
	if err != nil || snapshot == nil {
		return err
	}

	stack := Stack{namespace: snapshot.Namespace}
	read := &metricRead{stack: stack, key: key, cancel: cancel}
	c := p.controller
	if !c.watchMetricRead(read) {
		return nil
	}
	defer c.unwatchMetricRead(read)
	destinations, policy, err := c.cache.publicationSettings(setup, stack)
	if err != nil {
		return err
	}
	destination, ok := RecordingDestination(stack, destinations, policy, SignalMetrics, time.Now())
	target := ExportTarget{Stack: stack, Signal: SignalMetrics, Destination: destination}
	if !ok || metricDestinationKey(target) != key {
		return nil
	}
	gate := newExportGate(destination.Endpoint, destinations.ValidUntil(), otlpExportTimeout)
	gate.limit(policy.ValidUntil())
	defer gate.revoke()
	exporter, transport, err := p.factories.metricClient(setup, target, gate)
	if err != nil {
		return err
	}
	stop()
	defer transport.CloseIdleConnections()
	defer func() { _ = exporter.Shutdown(ctx) }()
	err = publication.publish(ctx, gate, exporter, snapshot)
	if errors.Is(err, errOTLPRejected) {
		return publication.backoff(ctx, snapshot.ReservedMS)
	}
	return err
}

// Refresh through the existing cache entry so an authoritative denial
// revokes resident recording gates as well. Join any outstanding refresh
// without extending the stack's idle lifetime or allocating a cache slot.
func (c *Cache) publicationSettings(ctx context.Context, stack Stack) (Destinations, Policy, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return Destinations{}, Policy{}, ErrExportDenied
	}
	entry := c.entries[stack]
	if entry == nil {
		c.mu.Unlock()
		return c.snapshots.ResolveSnapshots(ctx, stack, c.now())
	}
	if c.canStart(entry, destinationComponent) {
		c.start(entry, destinationComponent)
	}
	done := entry.slots[destinationComponent].pending.done
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return Destinations{}, Policy{}, ctx.Err()
	case <-done:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	result := c.result(entry, c.now())
	if c.closed || c.entries[stack] != entry || result.DestinationOutcome != LookupReady || result.PolicyOutcome != LookupReady {
		// A transient failure may leave usable data for recording. Never
		// authorize a background send from that stale result.
		return Destinations{}, Policy{}, ErrExportDenied
	}
	return result.Destinations, result.Policy, nil
}

// A background read must not fill the inference cache or create a new
// MetricProvider. Register it under the cache publication lock before fresh
// discovery so a concurrent disable or destination change cancels HTTP too.
type metricRead struct {
	stack  Stack
	key    [32]byte
	cancel context.CancelFunc
}

func (r *metricRead) matches(result CacheResult, now time.Time) bool {
	d, ok := RecordingDestination(r.stack, result.Destinations, result.Policy, SignalMetrics, now)
	return ok && metricDestinationKey(ExportTarget{Stack: r.stack, Signal: SignalMetrics, Destination: d}) == r.key
}

func (c *Controller) watchMetricRead(read *metricRead) bool {
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	if c.cache.closed {
		return false
	}
	if entry := c.cache.entries[read.stack]; entry != nil {
		now := c.cache.now()
		if !read.matches(c.cache.result(entry, now), now) {
			return false
		}
	}
	if c.metricReads == nil {
		c.metricReads = make(map[*metricRead]struct{})
	}
	c.metricReads[read] = struct{}{}
	return true
}

func (c *Controller) unwatchMetricRead(read *metricRead) {
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	delete(c.metricReads, read)
}
