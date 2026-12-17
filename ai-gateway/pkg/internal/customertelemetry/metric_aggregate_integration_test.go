package customertelemetry

import (
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/internal/metrictest"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
)

type producerFixture struct {
	DSN      string
	Endpoint string
	Cert     []byte
	Calls    int
}

func newMetricDelivery(t *testing.T, store metricstore.Store, endpoint string, roots *x509.CertPool) *OTLPDelivery {
	t.Helper()
	settings := testSettingsOptions(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, testSettingsBody(testSettingsHeaders(t, r), "", endpoint))
	}, nil)
	settings.AllowedOrigins = map[Signal][]string{SignalMetrics: {endpoint}}
	settings.Timeout = time.Second
	delivery, err := NewOTLPDelivery(OTLPDeliveryOptions{
		MetricStore: store, Settings: settings, WriteCredential: testWriteCredential(t),
		Roots: roots, Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	return delivery
}

func runMetricProcess(t *testing.T) {
	var cfg producerFixture
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&cfg))
	dsn, _, _ := strings.Cut(cfg.DSN, "?")
	db, err := metricstore.OpenDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	cert, err := x509.ParseCertificate(cfg.Cert)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	delivery := newMetricDelivery(t, metricstore.NewMySQL(db), cfg.Endpoint, roots)
	lease, _, err := delivery.Metrics.Acquire(t.Context(), testStack(t, "stacks-101"))
	require.NoError(t, err)
	defer lease.Release()
	p := lease.Value()
	meter := p.Meter(CustomerTraceScope)
	duration, err := meter.Float64Histogram(operationDuration)
	require.NoError(t, err)
	tokens, err := meter.Int64Histogram(tokenUsage)
	require.NoError(t, err)
	for range cfg.Calls {
		duration.Record(t.Context(), 0.25, metric.WithAttributes(attribute.String(operationName, "chat")))
		tokens.Record(t.Context(), 32, metric.WithAttributes(attribute.String(tokenType, "input")))
		p.catalog.calls.Add(t.Context(), 1, metric.WithAttributes(attribute.String(catalogName, "demo")))
	}
	require.NoError(t, p.ForceFlush(t.Context()))
	// Exit without shutdown. The next process must recover committed counters.
}

func TestE2EMetricAggregation(t *testing.T) {
	if os.Getenv("GATEWAY_METRIC_TEST_CHILD") == "1" {
		runMetricProcess(t)
		return
	}
	if os.Getenv("GATEWAY_TEST_MIMIR") != "1" {
		t.Skip("set GATEWAY_TEST_MIMIR=1 and METRICSTORE_TEST_MYSQL=1 for the local two-process POC")
	}
	t.Setenv("OTEL_METRIC_EXPORT_MAX_BATCH_SIZE", "1")
	db, dsn := metrictest.MySQL(t)
	_, err := db.ExecContext(t.Context(), metricstore.Schema)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), metricstore.PublisherSchema)
	require.NoError(t, err)
	mimir := metrictest.Mimir(t)
	var writes atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "101" || pass != testWriteToken || r.URL.Path != otlpPath(SignalMetrics) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, mimir+"/otlp/v1/metrics", r.Body)
		if !assert.NoError(t, err) {
			w.WriteHeader(500)
			return
		}
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("X-Scope-OrgID", "101")
		resp, err := http.DefaultClient.Do(req)
		if !assert.NoError(t, err) {
			w.WriteHeader(500)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		assert.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		writes.Add(1)
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
	}))
	defer server.Close()
	run := func(bursts ...int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		var children []*exec.Cmd
		var outputs []*bytes.Buffer
		for _, calls := range bursts {
			input, err := json.Marshal(producerFixture{dsn, server.URL, server.Certificate().Raw, calls})
			require.NoError(t, err)
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestE2EMetricAggregation$")
			child.Env = append(os.Environ(), "GATEWAY_METRIC_TEST_CHILD=1")
			child.Stdin = bytes.NewReader(input)
			buf := new(bytes.Buffer)
			child.Stdout, child.Stderr = buf, buf
			require.NoError(t, child.Start())
			children = append(children, child)
			outputs = append(outputs, buf)
		}
		for i, child := range children {
			err := child.Wait()
			require.NoError(t, err, outputs[i].String())
		}
	}
	check := func(want int) {
		t.Helper()
		var payload []byte
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT payload FROM customer_metric_state").Scan(&payload))
		state, err := loadAggregate(payload)
		require.NoError(t, err)
		require.Len(t, state.Series, 3)
		for name, p := range state.Series {
			switch {
			case strings.Contains(name, operationDuration):
				assert.Equal(t, float64(want)/4, p.Total.Seconds)
				assert.EqualValues(t, want, p.Total.Buckets[2])
			case strings.Contains(name, tokenUsage):
				assert.EqualValues(t, want*32, p.Total.Integer)
				assert.EqualValues(t, want, p.Total.Buckets[1])
			case strings.Contains(name, catalogCalls):
				assert.EqualValues(t, want, p.Total.Integer)
			default:
				t.Fatalf("unexpected series %q", name)
			}
		}
		t.Logf("MySQL after concurrent producers: %d observations, %d bytes", want, len(payload))
	}
	run(11, 5)
	check(16)
	require.Zero(t, writes.Load(), "producers never publish")
	// Start a fresh delivery after the producer processes have exited. It
	// must drain committed rows without acquiring or flushing any provider.
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	delivery := newMetricDelivery(t, metricstore.NewMySQL(db), server.URL, roots)
	defer func() {
		if delivery != nil {
			assert.NoError(t, delivery.Close(t.Context()))
		}
	}()
	wait := func(n int64) {
		t.Helper()
		require.Eventually(t, func() bool { return writes.Load() >= n }, metricInterval+15*time.Second, 100*time.Millisecond)
		require.Equal(t, n, writes.Load())
	}
	wait(2)
	first := mimirSamples(t, mimir, 16)
	run(3, 2)
	check(21)
	require.EqualValues(t, 2, writes.Load())
	wait(3)
	last := mimirSamples(t, mimir, 21)
	require.Len(t, first, 24)
	assert.Equal(t, len(first), len(last), "deployment must not multiply series")
	durationChecks := 0
	for _, row := range last {
		require.Len(t, row.Values, 3)
		if row.Metric["__name__"] == "gen_ai_client_operation_duration_count" {
			durationChecks++
			checkIncrease(t, mimir, row.Values[2][0].(float64), 21)
		}
	}
	require.Equal(t, 1, durationChecks)
	assert.EqualValues(t, 3, writes.Load())
	t.Logf("Mimir 3.2.7: %d series before and %d after replacement, %d OTLP writes", len(first), len(last), writes.Load())
	require.NoError(t, delivery.Close(t.Context()))
	delivery = nil
	var members int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT JSON_LENGTH(ownership,'$.members') FROM customer_metric_publishers").Scan(&members))
	require.Zero(t, members, "shutdown must release publisher membership")
	t.Run("expired publisher before HTTP", func(t *testing.T) { testExpiredPublisher(t, db) })
}

type mimirSeries struct {
	Metric map[string]string
	Values [][2]any
}

func mimirSamples(t *testing.T, mimir string, want int) []mimirSeries {
	t.Helper()
	var rows []mimirSeries
	query := `{__name__=~"gen_ai_.*|grafana_gateway_.*"}[5m]`
	endpoint := mimir + "/prometheus/api/v1/query?query=" + url.QueryEscape(query)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		require.NoError(t, err)
		req.Header.Set("X-Scope-OrgID", "101")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		var result struct {
			Data struct{ Result []mimirSeries }
		}
		err = json.NewDecoder(resp.Body).Decode(&result)
		_ = resp.Body.Close()
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		rows = result.Data.Result
		matched := 0
		for _, s := range rows {
			require.NotEmpty(t, s.Values)
			require.NotContains(t, s.Metric, "instance")
			require.NotContains(t, s.Metric, "service_instance_id")
			name := s.Metric["__name__"]
			val := s.Values[len(s.Values)-1][1]
			if (strings.HasSuffix(name, "_count") || strings.Contains(name, "catalog_call")) && val == strconv.Itoa(want) {
				matched++
			}
		}
		if matched == 3 {
			break
		}
		if deadline, _ := ctx.Deadline(); ctx.Err() != nil || time.Until(deadline) < time.Second {
			t.Fatalf("Mimir count mismatch for %d: %+v", want, rows)
		}
		time.Sleep(300 * time.Millisecond)
	}
	totals := 0
	buckets := map[string][]float64{}
	for _, s := range rows {
		require.Equal(t, "0", s.Values[0][1], "baseline for %s", s.Metric["__name__"])
		name := s.Metric["__name__"]
		val := s.Values[len(s.Values)-1][1]
		switch {
		case strings.HasSuffix(name, "_bucket"):
			bound, err := strconv.ParseFloat(s.Metric["le"], 64)
			require.NoError(t, err)
			buckets[name] = append(buckets[name], bound)
			sample := 0.25
			if strings.Contains(name, "token") {
				sample = 32
			}
			if bound < sample {
				assert.Equal(t, "0", val)
			} else {
				assert.Equal(t, strconv.Itoa(want), val)
			}
		case strings.HasSuffix(name, "_count") && strings.HasPrefix(name, "gen_ai_"):
			assert.Equal(t, strconv.Itoa(want), val)
		case strings.HasSuffix(name, "_sum") && strings.Contains(name, "duration"):
			assert.Equal(t, fmt.Sprint(float64(want)/4), val)
		case strings.HasSuffix(name, "_sum") && strings.Contains(name, "token"):
			assert.Equal(t, strconv.Itoa(want*32), val)
		case strings.Contains(name, "catalog_call"):
			assert.Equal(t, strconv.Itoa(want), val)
			totals++
		}
		for i := 1; i < len(s.Values); i++ {
			assert.Greater(t, s.Values[i][0].(float64), s.Values[i-1][0].(float64))
		}
	}
	require.Equal(t, 1, totals)
	assert.ElementsMatch(t, []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, math.Inf(1)}, buckets["gen_ai_client_operation_duration_bucket"])
	assert.ElementsMatch(t, []float64{16, 64, 256, 1024, 4096, 16384, 65536, 262144, math.Inf(1)}, buckets["gen_ai_client_token_usage_bucket"])
	return rows
}

// Pin evaluation to the last raw sample. A query ending later extrapolates
// past the last observation and need not match the known event count.
func checkIncrease(t *testing.T, mimir string, end float64, want int) {
	t.Helper()
	query := "sum(increase(gen_ai_client_operation_duration_count[5m]))"
	endpoint := mimir + "/prometheus/api/v1/query?query=" + url.QueryEscape(query) + "&time=" + strconv.FormatFloat(end, 'f', 3, 64)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	require.NoError(t, err)
	req.Header.Set("X-Scope-OrgID", "101")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var res struct {
		Data struct{ Result []struct{ Value [2]any } }
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&res))
	require.Len(t, res.Data.Result, 1)
	got, err := strconv.ParseFloat(fmt.Sprint(res.Data.Result[0].Value[1]), 64)
	require.NoError(t, err)
	t.Logf("Metric observation count from %s at the last sample: %g", query, got)
	assert.InDelta(t, float64(want), got, 0.001)
}

func testExpiredPublisher(t *testing.T, db *sql.DB) {
	var writes atomic.Int64
	p, _, target := seededPublisher(t, func(w http.ResponseWriter, _ *http.Request) {
		writes.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	ctx := t.Context()
	store := metricstore.NewMySQL(db)
	gate := newExportGate(target.Destination.Endpoint, time.Now().Add(time.Minute), otlpExportTimeout)
	defer gate.revoke()
	producer := newAggregateExporter(store, target, gate)
	require.NoError(t, producer.Export(ctx, cumulativeCalls(7)))
	member := store.NewPublisher()
	lease, err := member.Renew(ctx)
	require.NoError(t, err)
	p.factories.metricStore = lease
	c := p.controller.cache
	previous := c.snapshots
	next := store.NewPublisher()
	var takeover *metricstore.LeasedStore
	c.snapshots = snapshotResolverFunc(func(ctx context.Context, stack Stack, now time.Time) (Destinations, Policy, error) {
		// Simulate a long pause after reserving. The new owner must exclude
		// the paused writer when it resumes and reaches the HTTP transport.
		_, err := db.ExecContext(ctx, `UPDATE customer_metric_publishers
            SET ownership=JSON_SET(ownership,'$.members',JSON_OBJECT()) WHERE singleton=1`)
		require.NoError(t, err)
		takeover, err = next.Renew(ctx)
		require.NoError(t, err)
		return previous.ResolveSnapshots(ctx, stack, now)
	})
	key := metricDestinationKey(target)
	require.ErrorIs(t, p.send(ctx, key), metricstore.ErrLeaseLost)
	require.Zero(t, writes.Load())
	require.NoError(t, takeover.Check(ctx, key, time.Second))
	require.NoError(t, next.Release(ctx))
}
