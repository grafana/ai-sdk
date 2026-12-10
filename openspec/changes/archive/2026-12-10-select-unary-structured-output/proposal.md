## Why

OpenAI Responses may return draft commentary before its final JSON answer. The registered upstream selects the last final answer for unary structured output; Go currently loses that selection (#605).

## What Changes

- Add optional `GenerateResult.StructuredOutputText` with explicit empty-string presence.
- Produce the selection for OpenAI Responses and the shared Mantle adapter only for JSON response formats; preserve all content and metadata.
- Transform the selection in ExtractJSON and ExtractReasoning and preserve it through ProviderWire and both clients.
- Extend unary conformance snapshots and document the existing stream-collecting GenerateText boundary.

## Capabilities

### New Capabilities

- `unary-structured-output-selection`: optional unary selection, producers, transformations and transport semantics.

### Modified Capabilities

None.

## Impact

Provider contract, OpenAI/Mantle, middleware, ProviderWire schema, Grafana client, conformance snapshots and tests. No dependency upgrade, streaming protocol change, new core unary orchestration, live recording or external side effect.

## Non-goals

Changing GenerateText/Agent.Generate to use DoGenerate, selecting stream text, altering history, or filtering native Chat/Messages adapters.
