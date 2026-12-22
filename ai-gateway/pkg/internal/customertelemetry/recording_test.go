package customertelemetry

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/fallback"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	collectormetric "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestRecordingClient_IndependentSignals(t *testing.T) {
	for _, signal := range []Signal{SignalGenerations, SignalMetrics} {
		t.Run(string(signal), func(t *testing.T) {
			var posts atomic.Int32
			receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, otlpPath(signal), r.URL.Path)
				raw, err := io.ReadAll(r.Body)
				if !assert.NoError(t, err) {
					return
				}
				if signal == SignalGenerations {
					var p collectortrace.ExportTraceServiceRequest
					if !assert.NoError(t, proto.Unmarshal(raw, &p)) {
						return
					}
					assert.Len(t, p.GetResourceSpans(), 1)
					assert.Contains(t, string(raw), `"gateway.candidate.provider_instance":"secondary"`)
				} else {
					var p collectormetric.ExportMetricsServiceRequest
					if !assert.NoError(t, proto.Unmarshal(raw, &p)) {
						return
					}
					foundTokens := false
					assert.Contains(t, string(raw), catalogFallbacks)
					assert.NotContains(t, string(raw), "secondary")
					for _, res := range p.ResourceMetrics {
						for _, s := range res.ScopeMetrics {
							for _, m := range s.Metrics {
								if m.Name == tokenUsage {
									foundTokens = true
									assert.Len(t, m.GetHistogram().GetDataPoints(), 2, "cache/reasoning buckets must not contribute to token counts")
									totals := map[string]float64{}
									for _, point := range m.GetHistogram().GetDataPoints() {
										attrs := map[string]string{}
										for _, kv := range point.Attributes {
											attrs[kv.Key] = kv.Value.GetStringValue()
										}
										assert.Len(t, attrs, 3)
										assert.Equal(t, "inclusive", attrs[tokenSemantics])
										if posts.Load() == 1 {
											assert.EqualValues(t, 1, point.Count)
										} else {
											assert.Zero(t, point.Count)
										}
										totals[attrs[tokenType]] = point.GetSum()
									}
									if posts.Load() == 1 {
										assert.Equal(t, map[string]float64{"input": 8, "output": 4}, totals)
									} else {
										assert.Equal(t, map[string]float64{"input": 0, "output": 0}, totals)
									}
								}
							}
						}
					}
					assert.True(t, foundTokens, "missing token histogram")
				}
				posts.Add(1)
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			defer receiver.Close()
			opts := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, testSettingsBody(testSettingsHeaders(t, r), "", receiver.URL))
			}, nil)
			opts.AllowedOrigins = map[Signal][]string{signal: {receiver.URL}}
			roots := x509.NewCertPool()
			roots.AddCert(receiver.Certificate())
			d, err := NewOTLPDelivery(OTLPDeliveryOptions{Settings: opts, Roots: roots, Logger: slog.New(slog.DiscardHandler), WriteCredential: testWriteCredential(t)})
			require.NoError(t, err)
			defer func() { assert.NoError(t, d.Close(context.Background())) }()
			stack := testStack(t, "stacks-101")
			record := d.RecordingClient(t.Context(), stack, false)
			require.NotNil(t, record)
			generationCtx, r := record.Client.StartGeneration(t.Context(), agento11y.GenerationStart{Model: agento11y.ModelRef{Provider: "gateway", Name: "public"}})
			record.RecordCatalog(generationCtx, execution.CatalogOutcome{Catalog: "team", Decisions: []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected}, ProviderInstance: "secondary"})
			r.SetResult(agento11y.Generation{Usage: agento11y.TokenUsage{InputTokens: 8, OutputTokens: 4, CacheReadInputTokens: 2, ReasoningTokens: 1, InputSemantics: agento11y.TokenInputSemanticsInclusive}}, nil)
			r.End()
			record.Complete()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if signal == SignalMetrics {
				tl, _, err := d.Generations.Acquire(ctx, stack)
				assert.Nil(t, tl)
				assert.Error(t, err)
				ml, _, err := d.Metrics.Acquire(ctx, stack)
				require.NoError(t, err)
				defer ml.Release()
				require.NoError(t, ml.Value().ForceFlush(ctx))
			} else {
				ml, _, err := d.Metrics.Acquire(ctx, stack)
				assert.Nil(t, ml)
				assert.Error(t, err)
				tl, _, err := d.Generations.Acquire(ctx, stack)
				require.NoError(t, err)
				defer tl.Release()
				require.NoError(t, tl.Value().ForceFlush(ctx))
			}
			if signal == SignalMetrics {
				assert.EqualValues(t, 2, posts.Load())
			} else {
				assert.EqualValues(t, 1, posts.Load())
			}
		})
	}
}

func TestRecordingClient_RoutingCountersOnly(t *testing.T) {
	for _, metricsAllowed := range []bool{false, true} {
		t.Run(fmt.Sprintf("metrics allowed=%t", metricsAllowed), func(t *testing.T) {
			receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, otlpPath(SignalMetrics), r.URL.Path)
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			t.Cleanup(receiver.Close)
			settings := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, testSettingsBody(testSettingsHeaders(t, r), "", receiver.URL))
			}, nil)
			settings.AllowedOrigins = map[Signal][]string{SignalGenerations: {receiver.URL}}
			if metricsAllowed {
				settings.AllowedOrigins[SignalMetrics] = []string{receiver.URL}
			}
			roots := x509.NewCertPool()
			roots.AddCert(receiver.Certificate())
			var omissions [][2]string
			d, err := NewOTLPDelivery(OTLPDeliveryOptions{
				Settings: settings, Roots: roots, Logger: slog.New(slog.DiscardHandler), WriteCredential: testWriteCredential(t),
				ObserveOmission: func(signal, reason string) { omissions = append(omissions, [2]string{signal, reason}) },
			})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, d.Close(context.Background())) })
			var generationBuilds atomic.Int32
			buildGeneration := d.Generations.pool.factory
			d.Generations.pool.factory = func(ctx context.Context, target ExportTarget, gate *ExportGate) (Resource[TracePipeline], error) {
				generationBuilds.Add(1)
				return buildGeneration(ctx, target, gate)
			}
			stack := testStack(t, "stacks-101")
			countersOnly := d.RecordingClient(t.Context(), stack, true)
			if metricsAllowed {
				require.NotNil(t, countersOnly)
				assert.Nil(t, countersOnly.Client)
				assert.NotNil(t, countersOnly.counters)
				countersOnly.Complete()
			} else {
				assert.Nil(t, countersOnly)
			}
			assert.Zero(t, generationBuilds.Load())

			ordinary := d.RecordingClient(t.Context(), stack, false)
			require.NotNil(t, ordinary)
			ordinary.Complete()
			assert.EqualValues(t, 1, generationBuilds.Load(), "generation destination would have been acquired without opt-out")

			pool := d.Generations.pool
			pool.mu.Lock()
			binding := pool.current[poolKey{stack, SignalGenerations}]
			lastUsed := binding.lastUsed
			pool.mu.Unlock()
			warm := d.RecordingClient(t.Context(), stack, true)
			if metricsAllowed {
				require.NotNil(t, warm)
				assert.Nil(t, warm.Client)
				warm.Complete()
			} else {
				assert.Nil(t, warm)
			}
			pool.mu.Lock()
			assert.Equal(t, lastUsed, binding.lastUsed, "opt-out must not touch a warm generation binding")
			pool.mu.Unlock()
			assert.Empty(t, omissions, "intentional opt-out is not a recording error")
		})
	}
}

func TestRecordingClient_Omissions(t *testing.T) {
	for _, reason := range []string{"", "pool_capacity", "build"} {
		t.Run("generation/"+reason, func(t *testing.T) {
			var metricsReceived atomic.Int32
			receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == otlpPath(SignalMetrics) {
					raw, err := io.ReadAll(req.Body)
					var payload collectormetric.ExportMetricsServiceRequest
					if assert.NoError(t, err) && assert.NoError(t, proto.Unmarshal(raw, &payload)) {
						for _, res := range payload.ResourceMetrics {
							for _, scope := range res.ScopeMetrics {
								for _, m := range scope.Metrics {
									if m.Name == operationDuration {
										metricsReceived.Add(1)
									}
								}
							}
						}
					}
				}
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			t.Cleanup(receiver.Close)
			settings := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, testSettingsBody(testSettingsHeaders(t, r), "", receiver.URL))
			}, nil)
			settings.AllowedOrigins = map[Signal][]string{SignalGenerations: {receiver.URL}, SignalMetrics: {receiver.URL}}
			roots := x509.NewCertPool()
			roots.AddCert(receiver.Certificate())
			omissions := map[[2]string]int{}
			d, err := NewOTLPDelivery(OTLPDeliveryOptions{Settings: settings, Roots: roots, Logger: slog.New(slog.DiscardHandler),
				WriteCredential: testWriteCredential(t), ObserveOmission: func(signal, reason string) { omissions[[2]string{signal, reason}]++ },
			})
			require.NoError(t, err)
			defer func() { assert.NoError(t, d.Close(context.Background())) }()
			stack := testStack(t, "stacks-101")
			short, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			require.Nil(t, d.RecordingClient(short, stack, false))
			require.Equal(t, map[[2]string]int{{"all", "budget"}: 1}, omissions)
			canceled, stop := context.WithCancel(t.Context())
			stop()
			require.Nil(t, d.RecordingClient(canceled, stack, false))
			pool := d.Generations.pool
			switch reason {
			case "pool_capacity":
				pool.mu.Lock()
				pool.options.MaxResources = 1
				pool.mu.Unlock()
				other, _, err := d.Generations.Acquire(t.Context(), testStack(t, "stacks-202"))
				require.NoError(t, err)
				defer other.Release()
			case "build":
				pool.mu.Lock()
				pool.factory = func(context.Context, ExportTarget, *ExportGate) (Resource[TracePipeline], error) {
					return Resource[TracePipeline]{}, errors.New("private-construction-canary")
				}
				pool.mu.Unlock()
			}
			record := d.RecordingClient(t.Context(), stack, false)
			require.NotNil(t, record)
			_, rec := record.Client.StartGeneration(t.Context(), agento11y.GenerationStart{Model: agento11y.ModelRef{Provider: "gateway", Name: "public"}})
			rec.SetResult(agento11y.Generation{}, nil)
			rec.End()
			record.Complete()
			want := map[[2]string]int{{"all", "budget"}: 1, {"all", "canceled"}: 1}
			if reason != "" {
				want[[2]string{"generations", reason}] = 1
			}
			assert.Equal(t, want, omissions)
			meter, _, err := d.Metrics.Acquire(t.Context(), stack)
			require.NoError(t, err)
			defer meter.Release()
			require.NoError(t, meter.Value().ForceFlush(t.Context()))
			assert.EqualValues(t, 2, metricsReceived.Load())
			if reason == "" {
				t.Run("expired policy without refresh budget", func(t *testing.T) {
					cache := d.controller.cache
					cache.mu.Lock()
					cache.entries[stack].slots[policyComponent].value.validUntil = cache.now().Add(-time.Second)
					cache.mu.Unlock()
					limited, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
					defer cancel()
					require.Nil(t, d.RecordingClient(limited, stack, false))
					assert.Equal(t, map[[2]string]int{{"all", "budget"}: 2, {"all", "canceled"}: 1}, omissions)
				})
			}
		})
	}
}
