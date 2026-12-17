package gateway

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/customertelemetry/metricstore"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/metrictest"
)

func TestE2EGateway_SharedMetricDefaults(t *testing.T) {
	db, raw := metrictest.MySQL(t)
	for _, ddl := range []string{metricstore.Schema, metricstore.PublisherSchema} {
		_, err := db.ExecContext(t.Context(), ddl)
		require.NoError(t, err)
	}
	dsn, _, _ := strings.Cut(raw, "?")
	h, recv := newRecordingHarnessWithStore(t, false, http.StatusOK, map[string]string{
		metricDSNEnv: dsn,
	})
	require.NotNil(t, h.gateway.sinks.metricDB)
	status, body := do(t, recordingBYOKRequest(t, h, testNamespace, false))
	require.Equal(t, http.StatusOK, status, body)
	flushRecording(t, h, "1")
	var rows int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM customer_metric_state").Scan(&rows))
	require.Equal(t, 1, rows)
	require.Eventually(t, func() bool {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return recv.durations["1"][""] == 1
	}, 45*time.Second, 100*time.Millisecond)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT shard_count FROM customer_metric_publishers WHERE singleton=1").Scan(&count))
	assert.Equal(t, metricstore.DefaultShards, count)
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Len(t, recv.spans["1"], 1)
	assert.Empty(t, recv.metrics["2"])
}

func TestE2EGateway_SelfHostedMetricDefaults(t *testing.T) {
	if os.Getenv("GATEWAY_TEST_SELF_HOSTED_METRICS") != "1" {
		t.Skip("set GATEWAY_TEST_SELF_HOSTED_METRICS=1 for periodic in-memory collection and publication")
	}
	_, recv := recordSelfHostedCatalog(t)
	require.Eventually(t, func() bool {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return recv.durations["1"][""] == 1
	}, 80*time.Second, 100*time.Millisecond)
	recv.mu.Lock()
	defer recv.mu.Unlock()
	assert.Empty(t, recv.spans)
	assert.Empty(t, recv.metrics["2"])
}
