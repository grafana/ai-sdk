package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

type catalogPoint struct {
	instrument, catalog string
	position            int64
	outcome             string
}

func collectCatalogPoints(t *testing.T, measurements []*metricspb.Metric) map[catalogPoint]int64 {
	t.Helper()
	got := map[catalogPoint]int64{}
	for _, m := range measurements {
		sum := m.GetSum()
		require.NotNil(t, sum)
		assert.True(t, sum.IsMonotonic)
		assert.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, sum.AggregationTemporality)
		unit := "{call}"
		if m.Name == "grafana.gateway.catalog.attempt.count" {
			unit = "{attempt}"
		}
		assert.Equal(t, unit, m.Unit)
		for _, dp := range sum.DataPoints {
			attrs := catalogPointAttrs(dp.Attributes)
			assert.Len(t, attrs, 3)
			key := catalogPoint{m.Name, attrs["gateway.catalog"].GetStringValue(), attrs["gateway.candidate.position"].GetIntValue(), attrs["gateway.candidate.outcome"].GetStringValue()}
			got[key] = dp.GetAsInt()
			assert.Empty(t, dp.Exemplars)
		}
	}
	return got
}

func catalogPointAttrs(attrs []*commonpb.KeyValue) map[string]*commonpb.AnyValue {
	result := make(map[string]*commonpb.AnyValue, len(attrs))
	for _, kv := range attrs {
		result[kv.Key] = kv.Value
	}
	return result
}

func TestGateway_CatalogCustomerRecording(t *testing.T) {
	h, r := newRecordingHarness(t, true)
	var allFail, earlyError, lateError atomic.Bool
	useNativeAnthropicHandler(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case allFail.Load():
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"provider-error-canary"}}`)
		case earlyError.Load() && req.Header.Get("X-Api-Key") == endpointCatalogKey:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: error\ndata: "+`{"type":"error","error":{"type":"overloaded_error","message":"provider-error-canary"}}`+"\n\n")
		case lateError.Load():
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message_start\ndata: "+`{"type":"message_start","message":{"id":"mid","type":"message","role":"assistant","model":"backend-private","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`+"\n\nevent: error\ndata: "+`{"type":"error","error":{"type":"overloaded_error","message":"provider-error-canary"}}`+"\n\n")
		default:
			h.anthropic.handler().ServeHTTP(w, req)
		}
	}))
	call := func(id, name string, stream bool, success bool) {
		t.Helper()
		namespace := "stacks-" + id
		user := session(h.host.AddSession(types.TypeUser, "catalog-user-canary", namespace))
		url := namespacedURL(h.server.URL, namespace, "modelcatalogs/"+name+"/language-model")
		req := catalogLanguageRequest(t, url, "logical", strings.Replace(streamedCatalogBody, `"hi"`, `"prompt-canary"`, 1), stream, user)
		code, body := do(t, req)
		if success {
			require.Equal(t, http.StatusOK, code, body)
			require.NotContains(t, body, `"type":"error"`)
		} else {
			require.True(t, code >= 400 || strings.Contains(body, "error"), body)
		}
	}
	for id, name := range map[string]string{"1": "catalog-a", "2": "catalog-b", "3": "disabled"} {
		ns := "stacks-" + id
		doc := map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{
			"providers": map[string]any{"primary": map[string]any{"type": "anthropic"}, "backup": map[string]any{"type": "anthropic"}},
			"models":    map[string]any{"logical": map[string]any{"name": "Logical", "primary": map[string]any{"provider": "primary", "model": "native-primary"}, "fallback": []any{map[string]any{"provider": "backup", "model": "native-backup"}}}},
		}, "secure": map[string]any{"primary": map[string]any{"create": endpointCatalogKey}, "backup": map[string]any{"create": routeCatalogKey}}}
		data, err := json.Marshal(doc)
		require.NoError(t, err)
		code, body := sendObject(t, t.Context(), http.MethodPost, namespacedURL(h.server.URL, ns, "modelcatalogs"), h.namespaceToken(t, ns), string(data))
		require.Equal(t, http.StatusCreated, code, body)
	}
	call("1", "catalog-a", false, true)
	call("2", "catalog-b", true, true)
	call("3", "disabled", false, true)
	h.anthropic.failModel.Store("native-primary")
	h.anthropic.failMessage.Store("provider-error-canary")
	for _, stream := range []bool{false, true} {
		call("1", "catalog-a", stream, true)
	}
	allFail.Store(true)
	for _, stream := range []bool{false, true} {
		call("1", "catalog-a", stream, false)
	}
	allFail.Store(false)
	h.anthropic.failModel.Store("")
	earlyError.Store(true)
	call("1", "catalog-a", true, true)
	earlyError.Store(false)
	lateError.Store(true)
	call("1", "catalog-a", true, false)
	lateError.Store(false)
	status, body := do(t, languageRequest(t, t.Context(), h.url("language-model"), unaryBody, false, accessToken(h.serviceToken(t, testInternalService))))
	require.Equal(t, http.StatusOK, status, body)
	flushRecording(t, h, "1")
	flushRecording(t, h, "2")
	operator := h.metrics(t)
	assert.Contains(t, operator, `model="catalog"`)
	for _, private := range []string{"catalog-a", "catalog-b", "native-primary", "native-backup", "grafana.gateway.catalog"} {
		assert.NotContains(t, operator, private)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	const calls = "grafana.gateway.catalog.call.count"
	const attempts = "grafana.gateway.catalog.attempt.count"
	const fallbacks = "grafana.gateway.catalog.fallback.count"
	assert.Equal(t, map[catalogPoint]int64{
		{calls, "catalog-a", 1, "selected"}:     2,
		{calls, "catalog-a", 2, "selected"}:     3,
		{calls, "catalog-a", 2, "failed"}:       2,
		{attempts, "catalog-a", 1, "selected"}:  2,
		{attempts, "catalog-a", 1, "failed"}:    5,
		{attempts, "catalog-a", 2, "selected"}:  3,
		{attempts, "catalog-a", 2, "failed"}:    2,
		{fallbacks, "catalog-a", 2, "selected"}: 3,
		{fallbacks, "catalog-a", 2, "failed"}:   2,
	}, collectCatalogPoints(t, r.catalogMetrics["1"]))
	assert.Equal(t, map[catalogPoint]int64{{calls, "catalog-b", 1, "selected"}: 1,
		{attempts, "catalog-b", 1, "selected"}: 1}, collectCatalogPoints(t, r.catalogMetrics["2"]))
	assert.Empty(t, r.catalogMetrics["3"])
	assert.Empty(t, r.spans["3"])
	type serving struct {
		Catalog  string `json:"gateway.catalog"`
		Position int    `json:"gateway.candidate.position"`
		Provider string `json:"gateway.candidate.provider_instance"`
		Model    string `json:"gateway.candidate.model"`
	}
	seen := map[serving]int{}
	var failedAfterSelection int
	for _, id := range []string{"1", "2"} {
		for _, span := range r.spans[id] {
			attrs := catalogPointAttrs(span.Attributes)
			if attrs["agento11y.record"].GetStringValue() != "true" {
				continue
			}
			var winner serving
			raw := attrs["agento11y.generation.metadata"].GetStringValue()
			require.NoError(t, json.Unmarshal([]byte(raw), &winner))
			assert.Contains(t, raw, `"agento11y.sdk.content_capture_mode":"metadata_only"`)
			if winner.Position != 0 {
				if id == "2" {
					assert.Equal(t, "catalog-b", winner.Catalog)
				} else {
					assert.Equal(t, "catalog-a", winner.Catalog)
				}
			} else {
				assert.JSONEq(t, `{"agento11y.sdk.content_capture_mode":"metadata_only"}`, raw)
			}
			if winner.Position != 0 && span.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR {
				assert.Equal(t, serving{"catalog-a", 1, "primary", "native-primary"}, winner)
				failedAfterSelection++
			}
			seen[winner]++
		}
	}
	assert.Equal(t, 1, failedAfterSelection)
	assert.Equal(t, map[serving]int{
		{"catalog-a", 1, "primary", "native-primary"}: 2,
		{"catalog-a", 2, "backup", "native-backup"}:   3,
		{"catalog-b", 1, "primary", "native-primary"}: 1,
		{}: 2, // Only the two exhausted catalog calls have no selected candidate.
	}, seen)
}
