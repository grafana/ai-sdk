package customertelemetry

import (
	"context"
	"crypto/x509"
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
									for _, point := range m.GetHistogram().GetDataPoints() {
										assert.Len(t, point.Attributes, 2)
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
			record := d.RecordingClient(t.Context(), stack)
			require.NotNil(t, record)
			generationCtx, r := record.Client.StartGeneration(t.Context(), agento11y.GenerationStart{Model: agento11y.ModelRef{Provider: "gateway", Name: "public"}})
			record.RecordCatalog(generationCtx, execution.CatalogOutcome{Catalog: "team", Decisions: []fallback.AttemptOutcome{fallback.AttemptFailed, fallback.AttemptSelected}, ProviderInstance: "secondary"})
			r.SetResult(agento11y.Generation{Usage: agento11y.TokenUsage{InputTokens: 8, OutputTokens: 4, CacheReadInputTokens: 2, ReasoningTokens: 1}}, nil)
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
			assert.EqualValues(t, 1, posts.Load())
		})
	}
}
