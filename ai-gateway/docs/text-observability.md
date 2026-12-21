# Monitor the Gateway

The Gateway reports every request through Grafana's logs, metrics and traces,
and can also export model calls to Agent Observability. It records which model
was called, how the call went, how long it took and how many tokens it used.
It never records prompts, responses or credentials.

## Logs

Gateway logs appear in Grafana's log with `logger=plugin.grafana-aigateway-app`.
Each request writes one `http request completed` line:

| Field | Value |
|---|---|
| `route` | `config` for model listing, `language_model` for model calls, `chat_completions` for Chat Completions calls, `catalog_config` and `catalog_language_model` for a `ModelCatalog` resource's routes, and `unmatched` for a path the Gateway does not serve |
| `status` | Status class, such as `2xx` or `4xx` |
| `access` | `configured`, `byok` (bring your own key), `catalog` (a `ModelCatalog` resource's routes) or `refused` |
| `correlation_id` | ID that links the request to its attempt logs |
| `caller_identity` | The user or service account that called, as `user:<uid>` or `service-account:<uid>`, including when a Grafana service calls on its behalf. Absent when there is none, or when it is too long to log. |

Each model call also writes a start line and an end line with the model, the
outcome, usage, timing and the same `correlation_id` and `caller_identity`.
Unlisted operator calls use the qualified model ID. Model log fields omit it
if it exceeds 128 bytes or contains anything outside printable non-space ASCII.

When a request has more than one candidate, from a model's fallbacks or from
routing controls, each model the Gateway tries writes a
`gateway_physical_attempt` line with the same `correlation_id`, the provider and
model it tried, the outcome and whether a fallback followed. Use these lines to
see which provider answered a request. A request with one candidate writes no
attempt line. They reveal your provider configuration, so limit who can
read them.

Under heavy load the Gateway drops attempt lines rather than slow down model
calls. `grafana_ai_gateway_physical_attempt_dropped_total` counts the dropped
lines. It appears in the metrics only after the first drop.

`inference request ended` records an execution context ending observed before
or during teardown:
`budget_exhausted` for the Gateway's inference budget, `deadline_exceeded` for
an earlier incoming deadline, or `canceled` for incoming cancellation. If the
plugin RPC reports cancellation, the Gateway does not infer that Grafana's
deadline expired. The plugin logs both deadline reasons at Info. It filters
out the Debug cancellation record, but counts all three reasons regardless of
log level. The event does not use the HTTP status, which can remain 200 after
a stream has started.

## Metrics

Grafana serves the Gateway's metrics at
`/metrics/plugins/grafana-aigateway-app`. Listed operator calls use the canonical
model ID, so calls through an alias count under their model. Unlisted operator
calls share the fixed model label `unlisted` to keep series cardinality bounded.
Use another ID for any listed model you want to distinguish from that bucket.

| Metric | Measures |
|---|---|
| `aisdk_model_requests_total` | Model calls, by model, status, error type and finish reason |
| `aisdk_model_request_duration_seconds` | Model call duration |
| `aisdk_model_time_to_first_output_seconds` | Time until the model starts answering |
| `aisdk_model_tokens_total` | Tokens, by model and token type |
| `aisdk_model_inflight_requests` | Model calls in progress |
| `aisdk_model_stream_chunks_total` | Streamed parts, by type |
| `aisdk_model_inter_chunk_delay_seconds` | Time between streamed parts |
| `grafana_ai_gateway_access_decisions_total` | Requests, by access decision |
| `grafana_ai_gateway_inference_terminations_total` | Inference execution context endings observed before or during teardown, by the reason above |
| `grafana_ai_gateway_outbound_connection_wait_seconds` | Histogram of the time a provider request waited to obtain a connection. A tail in seconds means requests are queueing behind the 32 connections allowed per provider host, counted separately for streaming and unary calls; dialing a new connection also counts |
| `grafana_ai_gateway_agento11y_export_failures_total` | Failed Agent Observability exports, by cause |

Calls to models from a `ModelCatalog` resource count under the fixed model
`catalog`, so their series don't grow with the number of catalogs or models. A
model in the `model_catalog` setting whose ID is `catalog` shares those series;
give it another ID to tell them apart. Their model call log lines name the
`ModelCatalog` resource in `catalog`, and Agent Observability exports in the
`gateway.catalog` metadata; no metric names it. These calls write no
`gateway_physical_attempt` lines.

Grafana's own request metrics, such as `grafana_router_http_requests_total`,
count requests to the Gateway and their latency.

## Traces

When Grafana exports traces, it also traces requests to the Gateway, and the
Gateway's log lines include their `traceID` and `spanID`.

## Export to Agent Observability

The Gateway can send each model call to Agent Observability. Add these settings to the `[plugin.grafana-aigateway-app]` section:

```ini
agento11y_enabled = true
agento11y_endpoint = otlp.example.com:443
agento11y_token = $__file{/run/secrets/agento11y-token}
```

| Setting | Description |
|---|---|
| `agento11y_enabled` | `true` to export. Defaults to `false`. |
| `agento11y_protocol` | `grpc` (default) or `http`. |
| `agento11y_endpoint` | Collector address: `host:port` for gRPC, or a URL for HTTP. |
| `agento11y_tls` | Defaults to `true`. Set `false` only for a collector without TLS. |
| `agento11y_token` | Token for the collector. Required when exporting. |

The export includes the model, timing, token usage, how the call ended and the
caller in the `gateway.caller_identity` metadata, but no content. When one
stream carries several messages or responses, one export covers all of them, with the last finish reason and the last message's usage,
the same usage that logs and metrics report. If a stream stalls or is canceled
after a message finished, the export records the finished messages without a
timeout or cancellation error; logs and metrics still record the timeout or
cancellation. If the collector is slow or unavailable, model calls continue and
the export failure metric counts the lost records.

Configure the export only through these settings. If Grafana's environment
has `AGENTO11Y_*` or `SIGIL_*` variables, the Gateway does not start.

## What the Gateway does not record

The Gateway's logs, metrics and exports never include:

- prompts, responses, generated files, tool calls or citations;
- provider keys, Grafana tokens or request headers;
- names, email addresses or other user details.

Logs and exports name the calling user or service account by its ID; metrics
never do. In `cloud` mode, records of configured-model calls also name the
Grafana service that made the call, and records of calls to a `ModelCatalog`
resource name the calling service in both modes when the call came through
one.

Your application still receives everything the model returns, including
warnings, citations and response details. If you log those in your
application, apply your own access and retention rules; the
[structured logging guide](../../docs/middleware/structured-logging.md) shows
how to capture and redact them.

---

← [Sources](sources.md) · [Docs index](../../docs/README.md) · [AI Gateway](../README.md)
