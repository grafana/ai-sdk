package customertelemetry

import (
	"context"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentO11ySettings_Publication(t *testing.T) {
	const (
		enabled = iota
		disabled
		rotated
		unavailable
	)
	var mode atomic.Int32
	var reads atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	options := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
		ns := testSettingsHeaders(t, r)
		if reads.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		switch mode.Load() {
		case enabled:
			_, _ = io.WriteString(w, testSettingsBody(ns, "", testOTLPOrigin))
		case disabled:
			_, _ = io.WriteString(w, `{"kind":"Settings","spec":{"enabled":false}}`)
		case rotated:
			_, _ = io.WriteString(w, testSettingsBody(ns, "", testOTLPOrigin+":444"))
		case unavailable:
			http.Error(w, testErrorBody, http.StatusServiceUnavailable)
		}
	}, nil)
	defer unblock()
	options.AllowedOrigins = map[Signal][]string{SignalMetrics: {testOTLPOrigin, testOTLPOrigin + ":444"}}
	options.Validity = 2 * time.Second
	options.ResolveReference = func(_ context.Context, _ Stack, _ Signal) (CredentialRef, bool, error) {
		version := "original-host-version"
		if mode.Load() == rotated {
			version = "rotated-host-version"
		}
		return CredentialRef{Name: "metrics-write", Version: version}, true, nil
	}
	resolver, err := NewAgentO11ySettings(options)
	require.NoError(t, err)
	cacheOptions := cacheTestOptions()
	cacheOptions.RefreshInterval, cacheOptions.RetryInterval = 500*time.Millisecond, 100*time.Millisecond
	cacheOptions.MaintenanceInterval, cacheOptions.LookupTimeout = 50*time.Millisecond, 2*time.Second
	cacheOptions.IdleRetention = 20 * time.Second
	controller, delivery := newSnapshotTestDelivery(t, resolver, cacheOptions)
	stack := testStack(t, testSettingsNamespace)

	var waiters sync.WaitGroup
	for range 8 {
		waiters.Go(func() {
			result := controller.cache.Lookup(t.Context(), stack)
			assert.Equal(t, LookupReady, result.DestinationOutcome)
			assert.Equal(t, LookupReady, result.PolicyOutcome)
		})
	}
	select {
	case <-started:
	case <-time.After(cacheOptions.LookupTimeout):
		t.Fatal("settings request did not start")
	}
	unblock()
	waiters.Wait()

	first, policy := acquireDelivery(t, delivery, stack)
	require.EqualValues(t, 1, reads.Load())
	require.Equal(t, testOTLPOrigin+otlpPath(SignalMetrics), first.Value().target.Destination.Endpoint)

	mode.Store(disabled)
	require.Eventually(t, func() bool { return !first.Value().gate.valid() }, 3*time.Second, 10*time.Millisecond)
	state := controller.cache.Lookup(t.Context(), stack)
	require.Equal(t, LookupNotReady, state.DestinationOutcome)
	require.Equal(t, LookupNotReady, state.PolicyOutcome)
	assert.NotEqual(t, policy.Revision(), state.Policy.Revision())
	_, _, err = delivery.Acquire(t.Context(), stack)
	require.ErrorIs(t, err, ErrBinding)

	mode.Store(rotated)
	require.Eventually(t, func() bool {
		state := controller.cache.Lookup(t.Context(), stack)
		return state.Policy.Allows(stack, SignalMetrics, time.Now())
	}, 3*time.Second, 10*time.Millisecond)
	second, current := acquireDelivery(t, delivery, stack)
	assert.Equal(t, policy.Revision(), current.Revision())
	assert.Equal(t, testOTLPOrigin+":444"+otlpPath(SignalMetrics), second.Value().target.Destination.Endpoint)
	assert.Equal(t, "rotated-host-version", second.Value().target.Destination.Credential.Version)

	mode.Store(unavailable)
	require.Eventually(t, func() bool {
		state := controller.cache.Lookup(t.Context(), stack)
		return state.DestinationOutcome == LookupFailed && state.PolicyOutcome == LookupFailed &&
			state.Policy.Allows(stack, SignalMetrics, time.Now()) && second.Value().gate.valid()
	}, time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return !second.Value().gate.valid() }, 3*time.Second, 10*time.Millisecond)
	_, _, err = delivery.Acquire(t.Context(), stack)
	assert.ErrorIs(t, err, ErrBinding)
}

type snapshotResolverFunc func(context.Context, Stack, time.Time) (Destinations, Policy, error)

func (f snapshotResolverFunc) ResolveSnapshots(ctx context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
	return f(ctx, stack, now)
}

func TestSnapshotController_TimedOutPairCannotPublish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		unblock := make(chan struct{})
		resolve := snapshotResolverFunc(func(_ context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
			n := calls.Add(1)
			if n == 1 {
				<-unblock
			}
			d, err := cacheDestinations(stack, now, time.Minute)
			if err != nil {
				return Destinations{}, Policy{}, err
			}
			preference := PreferenceAbsent
			if n > 1 {
				preference = PreferenceDisabled
			}
			p, err := cachePolicy(stack, now, time.Minute, preference)
			return d, p, err
		})
		c, delivery := newSnapshotTestDelivery(t, resolve, cacheTestOptions())
		stack := testStack(t, testSettingsNamespace)

		state := c.cache.Lookup(t.Context(), stack)
		assert.Equal(t, LookupTimeout, state.DestinationOutcome)
		assert.Equal(t, LookupTimeout, state.PolicyOutcome)
		assert.EqualValues(t, 1, calls.Load())
		close(unblock)
		synctest.Wait()
		_, _, err := delivery.Acquire(t.Context(), stack)
		assert.ErrorIs(t, err, ErrBinding)
		time.Sleep(cacheTestOptions().RetryInterval)
		synctest.Wait()
		state = c.cache.Lookup(t.Context(), stack)
		assert.Equal(t, LookupReady, state.DestinationOutcome)
		assert.Equal(t, LookupNotReady, state.PolicyOutcome)
		_, _, err = delivery.Acquire(t.Context(), stack)
		assert.ErrorIs(t, err, ErrBinding)
		assert.EqualValues(t, 2, calls.Load())
	})
}

func newSnapshotTestDelivery(t *testing.T, resolver SnapshotResolver, options CacheOptions) (*Controller, *Delivery[*poolTestClient]) {
	t.Helper()
	pool, err := NewPool(func(_ context.Context, target ExportTarget, gate *ExportGate) (Resource[*poolTestClient], error) {
		return poolTestResource(target, gate), nil
	}, poolTestOptions())
	require.NoError(t, err)
	delivery, err := NewDelivery(SignalMetrics, pool)
	require.NoError(t, err)
	controller, err := NewSnapshotController(resolver, options, delivery)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, controller.Close(context.Background())) })
	return controller, delivery
}
