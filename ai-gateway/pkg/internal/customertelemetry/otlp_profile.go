package customertelemetry

import (
	"slices"
	"time"

	"github.com/grafana/agento11y/go/otelgenai"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/clientagent"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/codingagentkeys"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	// CustomerTraceScope identifies the Gateway's customer trace producer.
	CustomerTraceScope = "github.com/grafana/ai-sdk/ai-gateway/customer"
	// CustomerTraceName names the supported metadata-only model call span.
	CustomerTraceName = "gen_ai.request"

	operationDuration = "gen_ai.client.operation.duration"
	tokenUsage        = "gen_ai.client.token.usage"
	timeToFirstToken  = "gen_ai.client.time_to_first_token"
	operationName     = "gen_ai.operation.name"
	tokenType         = "gen_ai.token.type"
	tokenSemantics    = "gen_ai.token.semantics"
	agentName         = "gen_ai.agent.name"
	errorType         = "error.type"
)

func metricAttributes(instrument string) []string {
	switch instrument {
	case catalogCalls, catalogAttempts, catalogFallbacks:
		return []string{catalogName, candidatePosition, candidateOutcome}
	case operationDuration:
		return []string{operationName, errorType}
	case tokenUsage:
		return []string{operationName, tokenType, tokenSemantics, agentName}
	case timeToFirstToken:
		return []string{operationName}
	default:
		return nil
	}
}

func allowedDimension(kv attribute.KeyValue) bool {
	if kv.Value.Type() != attribute.STRING {
		return false
	}
	switch string(kv.Key) {
	case operationName:
		return kv.Value.AsString() == "chat" || kv.Value.AsString() == "text_completion"
	case tokenType:
		return kv.Value.AsString() == "input" || kv.Value.AsString() == "output"
	case tokenSemantics:
		return kv.Value.AsString() == "inclusive"
	case agentName:
		switch clientagent.Agent(kv.Value.AsString()) {
		case clientagent.ClaudeCode, clientagent.OpenCode, clientagent.Pi, clientagent.Codex:
			return true
		default:
			return false
		}
	case errorType:
		return slices.Contains([]string{"canceled", "timeout", "rate_limited", "provider_error", "other"}, kv.Value.AsString())
	default:
		return false
	}
}

func customerMetricView(instrument sdkmetric.Instrument) (sdkmetric.Stream, bool) {
	if stream, ok := catalogCounterView(instrument); ok {
		return stream, true
	}
	keys := metricAttributes(instrument.Name)
	if len(keys) == 0 || instrument.Kind != sdkmetric.InstrumentKindHistogram ||
		(instrument.Scope.Name != otelgenai.ScopeName && instrument.Scope.Name != CustomerTraceScope) {
		return sdkmetric.Stream{Aggregation: sdkmetric.AggregationDrop{}}, true
	}
	unit := "s"
	description := "Model call latency"
	bounds := []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	if instrument.Name == timeToFirstToken {
		description = "Time to first model token"
	}
	if instrument.Name == tokenUsage {
		unit = "{token}"
		description = "Model token usage"
		bounds = []float64{16, 64, 256, 1024, 4096, 16384, 65536, 262144}
	}
	return sdkmetric.Stream{
		Name: instrument.Name, Unit: unit, Description: description,
		Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: bounds},
		AttributeFilter: func(kv attribute.KeyValue) bool {
			return slices.Contains(keys, string(kv.Key)) && allowedDimension(kv)
		},
	}, true
}

type customerMeterProvider struct{ metric.MeterProvider }

func (p customerMeterProvider) Meter(name string, _ ...metric.MeterOption) metric.Meter {
	return p.MeterProvider.Meter(name)
}

type customerSpanProcessor struct{ sdktrace.SpanProcessor }

func (p customerSpanProcessor) OnEnd(span sdktrace.ReadOnlySpan) {
	if span.InstrumentationScope().Name != CustomerTraceScope || span.Name() != CustomerTraceName {
		return
	}
	attrs := make([]attribute.KeyValue, 0, 2)
	for _, kv := range span.Attributes() {
		if (kv.Key == operationName || kv.Key == errorType) && allowedDimension(kv) {
			attrs = append(attrs, kv)
		}
	}
	p.SpanProcessor.OnEnd(customerSpan{
		attrs: attrs, start: span.StartTime(), end: span.EndTime(), code: sdktrace.Status{Code: span.Status().Code},
		span:   span.SpanContext().WithTraceState(trace.TraceState{}),
		parent: span.Parent().WithTraceState(trace.TraceState{}),
	})
}

type customerSpan struct {
	sdktrace.ReadOnlySpan
	attrs        []attribute.KeyValue
	start, end   time.Time
	span, parent trace.SpanContext
	code         sdktrace.Status
}

func (s customerSpan) Name() string                     { return CustomerTraceName }
func (s customerSpan) Attributes() []attribute.KeyValue { return s.attrs }
func (s customerSpan) Events() []sdktrace.Event         { return nil }
func (s customerSpan) Links() []sdktrace.Link           { return nil }
func (s customerSpan) Status() sdktrace.Status          { return s.code }
func (s customerSpan) SpanKind() trace.SpanKind         { return trace.SpanKindClient }
func (s customerSpan) StartTime() time.Time             { return s.start }
func (s customerSpan) EndTime() time.Time               { return s.end }
func (s customerSpan) SpanContext() trace.SpanContext   { return s.span }
func (s customerSpan) Parent() trace.SpanContext        { return s.parent }
func (s customerSpan) Resource() *resource.Resource     { return resource.Empty() }
func (s customerSpan) DroppedAttributes() int           { return 0 }
func (s customerSpan) DroppedEvents() int               { return 0 }
func (s customerSpan) DroppedLinks() int                { return 0 }
func (s customerSpan) ChildSpanCount() int              { return 0 }
func (s customerSpan) InstrumentationScope() instrumentation.Scope {
	return instrumentation.Scope{Name: CustomerTraceScope}
}

type generationSpanProcessor struct{ sdktrace.SpanProcessor }

func (p generationSpanProcessor) OnEnd(span sdktrace.ReadOnlySpan) {
	if span.InstrumentationScope().Name != otelgenai.ScopeName {
		return
	}
	var attrs []attribute.KeyValue
	var marked, identified, attributed bool
	var owner codingagentkeys.OwnerAccount
	for _, kv := range span.Attributes() {
		switch kv.Key {
		case "agento11y.record":
			marked = kv.Value.AsString() == "true"
		case "agento11y.generation.id":
			identified = kv.Value.AsString() != ""
		case ownerAccountID:
			owner.ID = kv.Value.AsInt64()
			continue
		case ownerAccountUID:
			owner.UID = kv.Value.AsString()
			continue
		case agentName:
			if clientagent.BaseAgent(kv.Value.AsString()) == "" {
				continue
			}
			attributed = true
		case "agento11y.sdk.name", "gen_ai.operation.name", "gen_ai.provider.name", "gen_ai.request.model",
			"gen_ai.conversation.id", "gen_ai.request.stream", "gen_ai.response.finish_reasons",
			"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.cache_read.input_tokens",
			"gen_ai.usage.cache_creation.input_tokens", "gen_ai.usage.reasoning.output_tokens",
			"gen_ai.token.semantics", "agento11y.gen_ai.usage.total_tokens", "error.type", "error.category":
		default:
			continue
		}
		attrs = append(attrs, kv)
	}
	if !marked || !identified {
		return
	}
	if !attributed {
		owner = codingagentkeys.OwnerAccount{}
	}
	p.SpanProcessor.OnEnd(generationSpan{
		customerSpan: customerSpan{attrs: attrs, start: span.StartTime(), end: span.EndTime(),
			span: span.SpanContext().WithTraceState(trace.TraceState{}), code: sdktrace.Status{Code: span.Status().Code}},
		name: span.Name(), metadata: catalogGenerationMetadata(span.Attributes()), account: owner,
	})
}

type generationSpan struct {
	customerSpan
	name     string
	metadata generationMetadata
	account  codingagentkeys.OwnerAccount
}

func (s generationSpan) Attributes() []attribute.KeyValue {
	return append(s.attrs[:len(s.attrs):len(s.attrs)], s.metadata.attribute())
}

func (s generationSpan) Name() string { return s.name }
func (s generationSpan) InstrumentationScope() instrumentation.Scope {
	return instrumentation.Scope{Name: otelgenai.ScopeName}
}
