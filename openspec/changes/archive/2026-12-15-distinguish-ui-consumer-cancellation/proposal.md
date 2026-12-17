# Proposal

## Why

A composed UI stream exposes only a receive-only channel, so abandoning consumption cannot be reported separately from a producer abort. Issue #294 calls for the consumer-only cancellation indication already present in registered `ai@7.1.1`.

## What Changes

- Add an opt-in context-aware composed-stream constructor, preserving the existing constructor and channel API.
- Add `IsCancelled` to finish callback state and expose the writer's context so cooperative producers can stop.
- Stop blocked forwarding/writes/merges on consumer cancellation, invoke the callback once with the partial assembled response, and preserve observed producer abort/error precedence.
- Document HTTP request-context wiring and cover deterministic channel and HTTP cancellation.

## Capabilities

### New Capabilities

- `ui-stream-consumer-cancellation`: explicit consumer cancellation and its composed-stream finish callback contract.

### Modified Capabilities

None.

## Impact

Root `stream.go`, focused root tests, a cross-language integration scenario, and the streaming HTTP guide. No provider payload, SSE schema, dependency, or registered baseline changes. Ordinary `StreamText` cancellation and asynchronous merge ownership remain separate work.
