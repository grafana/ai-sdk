# Proposal

## Why

The Grafana client buffers an arbitrarily large SSE event, whereas the registered Gateway client uses the provider-utils 64 Mi-character backstop. A never-ending event can exhaust memory; issue #976 requests a fixed per-event bound.

## What Changes

- Reject event data above 64 × 1024 × 1024 UTF-16 code units through the existing terminal, non-retryable protocol-error path, including incomplete lines.
- Bound pending ignored lines as well, preserving incremental parsing and cleanup.
- Keep cumulative stream size and event count unlimited, the 2 GiB buffered-body backstop, and the absence of configurable limits.
- Update the client specification, godoc, guide and parity evidence.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `grafana-gateway-client`: fixed SSE event backstop and resource-bound guidance.

## Impact

Private Grafana client parser, focused synthetic tests and frontend integration. No public API, dependency, ProviderWire shape, baseline version or recorded fixture changes. PR #1014 refactors the same framer but explicitly leaves runtime bounds to #976; integration may need to carry this policy into its shared reader.
