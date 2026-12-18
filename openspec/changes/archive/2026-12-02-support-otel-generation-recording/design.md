## Context

The registered Vercel baseline is `ai@7.0.184` and `@ai-sdk/provider@4.0.39`. Its language model wrapper delegates generate and stream calls to the middleware chain. Agent Observability generation export is a Grafana Go extension. Provider results and frontend wire formats are outside the change.

## Decisions

Use the caller's resolved AgentO11y Go v0.20.1 client. It selects the generation protocol, starts a child span and supplies the recording lifecycle. A second exporter in the middleware would duplicate that responsibility. Keep native identity values and the current preflight transform contract.

Map immediate failures through the same request mapper and final filter as successful unary calls, passing a nil response. Keep the recording seed small so request content never enters start attributes. Restricted callers must supply approved identity and metadata before start. The SDK owns content mode and error redaction.

Finish a streaming generation when observation terminates. The tracer provider owns sampling and export. The client can force-flush finished spans and the application owns shutdown of shared providers.

## Scope and trade-offs

An unsampled span can coexist with a duration metric. The SDK's raw instruments and dimensions require application-specific views for a restricted metric profile. OTLP acceptance and flush do not acknowledge backend persistence. Customer discovery, authorization, routing and metric profiles belong to the Gateway integration.
