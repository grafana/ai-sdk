# Agent Observability

Grafana Agent Observability helps teams investigate model and agent behavior,
including inputs, outputs, usage, errors, multi-step relationships, and the
provider that served a routed call. Add `middleware/agentobservability` to send
those generations to Grafana and optionally evaluate policy before a provider
call.

## Install and wrap a model

```bash
go get github.com/grafana/ai-sdk/middleware/agentobservability
```

```go
import (
	"github.com/grafana/ai-sdk/middleware/agentobservability"
	"github.com/grafana/agento11y/go/agento11y"
)

model := agentobservability.Wrap(baseModel, agentobservability.WrapOptions{
	ClientResolver: func(ctx context.Context) *agento11y.Client {
		return clientForRequest(ctx)
	},
	ContextProvider: contextInfoForRequest,
	Hooks: agentobservability.HooksOptions{
		Enabled: func(ctx context.Context) bool {
			return hooksEnabled(ctx)
		},
		MaxLatency: 5 * time.Second,
	},
})
```

See the official [Agent Observability Go setup guide](https://grafana.com/docs/grafana-cloud/machine-learning/ai-observability/get-started/go/)
for creating and configuring the underlying SDK client.

## Resolve clients per request

`ClientResolver` chooses the SDK client from the call context. This supports
multi-tenant routing without coupling the middleware to application tenant
types. Returning `nil` makes recording and hooks no-ops for that request.

`ContextProvider` supplies approved user, tag, agent, and metadata fields. Keep
sensitive and high-cardinality values aligned with retention, access, and tenant
policies.

## Apply preflight policy

Hooks can:

- allow the provider call unchanged;
- deny it before the model is called;
- transform supported input before continuing.

Handle `ErrHookDenied` as a policy outcome. Give hook evaluation a bounded
latency and decide how the application should handle policy-service
unavailability.

Transforms are validated **after the agento11y client decodes and normalizes the
hook response**. An empty wire transform is a no-op. The client may normalize
unknown roles to user, drop unsupported parts, recover encoded JSON payloads,
and discard part metadata. The middleware cannot validate information removed
by that decoding step.

A non-empty normalized transform replaces the prompt and retained tools; it is
not a patch. Denials take precedence. Unusable normalized messages, unsafe tool
changes, changed signed reasoning, and transforms of prompts with undisclosed
media still fail closed. Provider-specific tool parts whose required
discriminators are discarded also fail closed rather than becoming ordinary
tool calls. The client adds available conversation and trace correlation to hook
requests; media remains excluded.

Recording and hook requests normalize tool-call inputs and tool input schemas
without rounding numbers. When matching retained tools and parts, whitespace
outside strings and object member order can differ. Numbers in the decoded
values are compared by their original spelling: `1` does not match `1.0` or
`1e0`. A match keeps the original payload and provider fields. When the hook
client discards a tool-call discriminator, only ordinary calls can be rebuilt
from the normalized response. The mapper copies opaque bytes unchanged.
Original signed-reasoning metadata still requires one non-empty signature and
no other members.

## Record media

Recording maps provider `file` and `reasoning-file` content to Agent
Observability media for prompts, generated results, and streams. This does not
add provider content types or UI message chunks, or change model requests and
responses. Hook evaluation excludes media to avoid widening the preflight
disclosure boundary.

Only image and video media are recorded. The mapper accepts valid data URLs and
HTTP(S) URLs, or converts byte and base64 payloads to data URLs. It determines a
concrete MIME type from the declared media type, data URL, filename, URL path, or
sniffed inline bytes, in that order. Conflicting, malformed, ambiguous, and
unsupported media is skipped, as are provider file references, inline text file
data, URL credentials, and non-HTTP URL schemes. Streamed assistant parts retain
the order of their first provider events.

Remote URLs are stored verbatim, including signed query parameters, and are not
fetched by the middleware. Inline bytes grow to approximately 4/3 of their
original size when base64 encoded. The middleware applies no additional size
cap before conversion. Provider limits constrain source payloads and the
agento11y exporter limit constrains uploads, but neither prevents local
validation, cloning, or base64 encoding from consuming memory first. Configure
the agento11y client's content capture mode and retention policy before
recording sensitive media. Metadata-only capture strips media URLs before
export.

## Record generation relationships

Recording captures unary and streaming generations, including results, usage,
and errors. Streaming usage comes from the last `finish`: each counter it
reports wins, and counters it omits keep the greatest value seen in that
response. Before any `finish`, each counter keeps its greatest observed value.
Input totals are marked as
cache-inclusive in exported generations, spans, and token metrics; cache reads
and writes are already included and are not added again. Context helpers relate
parent, child, and linked generations across agents and tool workflows. Use
these helpers for generation relationships and reserve generic enrichment for
other provider-bound metadata.

A stream can carry several responses or messages, each ending in its own
`finish`. Recording covers all of them in one generation, with the last finish
reason and the last message's usage, as upstream `streamText` reports it. Usage
is not summed across messages, so it can understate a multi-message total. The
generation is recorded when
the stream closes or its context ends, not at the first `finish`. Drain the
stream to the end, or wait for `OnRecordComplete`, before you close a shared
client. A consumer that stops at `finish` and cancels still records the finished
messages without a cancellation error.

For gateway providers, response metadata can identify the backend model while
transport metadata retains the gateway identity. This supports provider and cost
attribution for routed calls.

## Compose middleware deliberately

`agentobservability.Stack` returns the standard hooks-then-recording order. Use
the individual middleware constructors when composing with logging, Prometheus,
or enrichment.

Ordering determines whether another middleware sees denied attempts,
transformed parameters, or only calls that passed policy. Test both allowed and
denied paths.

## Export generations over OpenTelemetry

Choose the transport when you construct the client returned by
`ClientResolver`. Direct HTTP and gRPC clients use their existing generation
endpoint. With the experimental OTel protocol, the SDK exports each valid
sampled generation as one client span marked with `agento11y.record="true"`
and `agento11y.generation.id`. Configure a trace destination that can ingest
that schema. A generic OTLP receiver can accept the span without storing an
Agent Observability generation.

For example, given an OTLP trace exporter and an application-owned meter
provider, create a tracer provider with an explicit sampling decision:

```go
tp := sdktrace.NewTracerProvider(
    sdktrace.WithBatcher(traceExporter),
    sdktrace.WithSampler(sdktrace.AlwaysSample()),
)
cfg := agento11y.DefaultConfig()
cfg.EnableExperimentalFeatures = new(true)
cfg.GenerationExport.Protocol = agento11y.GenerationExportProtocolOTel
cfg.TracerProvider = tp
cfg.MeterProvider = meterProvider
cfg.Flusher = tp
cfg.ContentCapture = agento11y.ContentCaptureModeMetadataOnly
client := agento11y.NewClient(cfg)
```

Here `sdktrace` is `go.opentelemetry.io/otel/sdk/trace`. The sampler records a
generation even under an unsampled parent while retaining the parent trace ID.
A dropping sampler can omit the entire generation. The meter provider can
still record duration and usage. Use an explicit no-op meter provider if those
metrics are unwanted. Instrument selection and dimension filtering belong to
the application. In particular, first-chunk timing can include non-text output.

Select capture before starting the generation. Metadata-only omits the message,
system instruction, and tool-definition documents from the generation span.
Approved metadata, tags, identity and request controls can still be exported.
For a restricted recording, use `ContextProvidedOnly`, return only approved
fields from `ContextProvider`, and configure trusted client defaults and
resource attributes. A final `GenerationFilter` cannot retract values seen by
the sampler or inherited from the generation start.

If a provider rejects a call before returning a result or stream, the SDK's
default capture mode (`no_tool_content`) can export the failed request's
prompt and tool definitions through HTTP, gRPC, or OTel. That mode limits
content on separate tool-execution spans. Choose `metadata_only` to omit the
content documents from a generation span. If the rejected request cannot be
represented as a valid generation, the middleware passes a minimal record
through the final filter and records the provider error with its original
generation and conversation IDs. In OTel mode `full_with_metadata_spans`
resolves to full capture because the span carries the generation.

Wait for active recordings to finish, then call `client.Shutdown(ctx)` with
a bounded context. The client calls the configured flusher. The application
shuts down its tracer and meter providers after all clients using them have
finished. Exporter failures are reported by the OTel pipeline and leave the
model result or provider error intact. Sampling, queues, attribute limits and
downstream rejection can affect delivery. To verify storage, query the
generation by ID.

## Reference

- [`middleware/agentobservability`](https://pkg.go.dev/github.com/grafana/ai-sdk/middleware/agentobservability)
- [Grafana Agent Observability documentation](https://grafana.com/docs/grafana-cloud/monitor-applications/ai-observability/)
- [Middleware overview](overview.md)

---

← [Prometheus metrics](prometheus.md) · [Docs index](../README.md) · [Production checklist →](../best-practices/production.md)
