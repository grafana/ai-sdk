package agentobservability

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/grafana/agento11y/go/agento11y"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestConformance_OTLPExport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sampler sdktrace.Sampler
		sampled bool
		reject  bool
	}{
		{"sample even under unsampled parent", sdktrace.AlwaysSample(), true, false},
		{"drop generation and retain metrics", sdktrace.NeverSample(), false, false},
		{"export rejection preserves inference", sdktrace.AlwaysSample(), true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, reader, received := newOTLPWireClient(t, tc.sampler, tc.reject)
			ctx := t.Context()

			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, Remote: true,
			})
			ctx = trace.ContextWithRemoteSpanContext(ctx, parent)
			ctx = agento11y.WithTag(ctx, "private", "CANARY-ambient-tag")
			ctx = agento11y.WithAgentName(ctx, "CANARY-ambient-agent")
			params := provider.CallOptions{
				Prompt:  []provider.Message{provider.NewSystemMessage("CANARY-system"), provider.UserText("CANARY-input")},
				Tools:   []provider.Tool{{Type: provider.ToolTypeFunction, Name: "CANARY-tool", InputSchema: json.RawMessage(`{"type":"object"}`)}},
				Headers: map[string]string{"X-Capture-Test": "CANARY-header"},
			}
			callErr := errors.New("CANARY-provider-error")
			result := &provider.GenerateResult{Content: []provider.GenerateContentPart{{Type: provider.ContentText, Text: "CANARY-output"}}}
			var generationContexts []trace.SpanContext
			captureContext := func(ctx context.Context) {
				sc := trace.SpanContextFromContext(ctx)
				assert.Equal(t, parent.TraceID(), sc.TraceID())
				assert.Equal(t, tc.sampled, sc.IsSampled())
				generationContexts = append(generationContexts, sc)
			}
			upstream := make(chan provider.StreamPart, 3)
			finish := provider.FinishReason{Unified: provider.FinishReasonStop}
			upstream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &finish, Usage: &provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: new(9)}}}
			upstream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "answer", Delta: "CANARY-stream-output"}
			upstream <- provider.StreamPart{Type: provider.PartFinish, FinishReason: &finish, Usage: &provider.Usage{OutputTokens: provider.OutputTokenUsage{Total: new(4)}}}
			defer close(upstream)
			model := &mockLanguageModel{provider_: "openai", modelID: "test-model",
				doGenerate: func(ctx context.Context, p provider.CallOptions) (*provider.GenerateResult, error) {
					captureContext(ctx)
					assert.Equal(t, params, p)
					if len(generationContexts) == 2 {
						return nil, callErr
					}
					return result, nil
				},
				doStream: func(ctx context.Context, p provider.CallOptions) (*provider.StreamResult, error) {
					captureContext(ctx)
					assert.Equal(t, params, p)
					return &provider.StreamResult{Stream: upstream}, nil
				},
			}
			complete := make(chan struct{}, 3)
			wrapped := Wrap(model, WrapOptions{Recording: RecordingOptions{
				ClientResolver: func(context.Context) *agento11y.Client { return client },
				ContextSource:  ContextProvidedOnly,
				ContextProvider: func(context.Context) ContextInfo {
					return ContextInfo{ConversationID: "approved-conversation", Metadata: map[string]any{"classification": "approved-metadata"}}
				},
				OnRecordComplete: func() { complete <- struct{}{} },
			}})
			got, err := wrapped.DoGenerate(ctx, params)
			require.NoError(t, err)
			assert.Same(t, result, got)
			_, err = wrapped.DoGenerate(ctx, params)
			require.ErrorIs(t, err, callErr)
			streamCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			stream, err := wrapped.DoStream(streamCtx, params)
			require.NoError(t, err)
			require.Equal(t, provider.PartFinish, (<-stream.Stream).Type)
			require.Equal(t, "CANARY-stream-output", (<-stream.Stream).Delta)
			require.Equal(t, provider.PartFinish, (<-stream.Stream).Type)
			cancel()
			for range 3 {
				select {
				case <-complete:
				case <-time.After(2 * time.Second):
					require.FailNow(t, "generation did not complete")
				}
			}
			require.NoError(t, client.Flush(ctx))
			var metricData metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(ctx, &metricData))
			metrics, err := json.Marshal(metricData.ScopeMetrics)
			require.NoError(t, err)
			assert.Contains(t, string(metrics), "gen_ai.client.operation.duration")
			assert.NotContains(t, string(metrics), "CANARY-")

			requests := received()
			if !tc.sampled {
				assert.Empty(t, requests)
				return
			}
			checkOTLPGenerations(t, requests, parent, generationContexts)
		})
	}
}

func newOTLPWireClient(t *testing.T, sampler sdktrace.Sampler, reject bool) (*agento11y.Client, *sdkmetric.ManualReader, func() []*collector.ExportTraceServiceRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []*collector.ExportTraceServiceRequest
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/traces", r.URL.Path)
		assert.Equal(t, "application/x-protobuf", r.Header.Get("Content-Type"))
		body, err := io.ReadAll(r.Body)
		req := &collector.ExportTraceServiceRequest{}
		if !assert.NoError(t, err) || !assert.NoError(t, proto.Unmarshal(body, req)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		if reject {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	ctx := t.Context()
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(server.URL+"/v1/traces"),
		otlptracehttp.WithHTTPClient(server.Client()),
		otlptracehttp.WithCompression(otlptracehttp.NoCompression),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	require.NoError(t, err)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sampler), sdktrace.WithSyncer(exporter))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { assert.NoError(t, mp.Shutdown(context.Background())) })
	t.Cleanup(func() { assert.NoError(t, tp.Shutdown(context.Background())) })
	cfg := agento11y.DefaultConfig()
	cfg.EnableExperimentalFeatures = new(true)
	cfg.GenerationExport.Protocol = agento11y.GenerationExportProtocolOTel
	cfg.TracerProvider, cfg.MeterProvider, cfg.Flusher = tp, mp, tp
	cfg.ContentCapture = agento11y.ContentCaptureModeMetadataOnly
	client := agento11y.NewClient(cfg)
	t.Cleanup(func() { assert.NoError(t, client.Shutdown(context.Background())) })

	return client, reader, func() []*collector.ExportTraceServiceRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

func checkOTLPGenerations(t *testing.T, requests []*collector.ExportTraceServiceRequest, parent trace.SpanContext, generationContexts []trace.SpanContext) {
	t.Helper()
	var spans []*tracepb.Span
	for _, req := range requests {
		wire, err := protojson.Marshal(req)
		require.NoError(t, err)
		assert.NotContains(t, string(wire), "CANARY-")
		for _, rs := range req.ResourceSpans {
			for _, scope := range rs.ScopeSpans {
				assert.Equal(t, "https://opentelemetry.io/schemas/1.41.0", scope.SchemaUrl)
				spans = append(spans, scope.Spans...)
			}
		}
	}
	require.Len(t, spans, 3)
	require.Len(t, generationContexts, len(spans))
	ids := map[string]bool{}
	for i, span := range spans {
		traceID, spanID, parentID := parent.TraceID(), generationContexts[i].SpanID(), parent.SpanID()
		assert.Equal(t, traceID[:], span.TraceId)
		assert.Equal(t, spanID[:], span.SpanId)
		assert.Equal(t, parentID[:], span.ParentSpanId)
		assert.Equal(t, tracepb.Span_SPAN_KIND_CLIENT, span.Kind)
		attrs := map[string]*common.AnyValue{}
		for _, attr := range span.Attributes {
			attrs[attr.Key] = attr.Value
		}
		id := attrs["agento11y.generation.id"].GetStringValue()
		assert.NotEmpty(t, id)
		assert.False(t, ids[id])
		ids[id] = true
		assert.Equal(t, "true", attrs["agento11y.record"].GetStringValue())
		assert.Equal(t, "approved-conversation", attrs["gen_ai.conversation.id"].GetStringValue())
		assert.Contains(t, attrs["agento11y.generation.metadata"].GetStringValue(), "approved-metadata")
		for _, key := range []string{"gen_ai.input.messages", "gen_ai.output.messages", "gen_ai.system_instructions", "gen_ai.tool.definitions"} {
			assert.NotContains(t, attrs, key)
		}
		if i == 1 {
			assert.Equal(t, tracepb.Status_STATUS_CODE_ERROR, span.GetStatus().GetCode())
			assert.NotEmpty(t, span.Events)
		}
		if i == 2 {
			assert.NotEqual(t, tracepb.Status_STATUS_CODE_ERROR, span.GetStatus().GetCode())
			assert.Equal(t, int64(4), attrs["gen_ai.usage.output_tokens"].GetIntValue())
		}
	}
}
