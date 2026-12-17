## Why

A mounted client can match the recorded final result even when the Gateway buffers every stream. Replay also always returns HTTP 200, hiding recorded transport metadata.

## What Changes

- Hold each recorded inbound Chat and Messages stream after its first SSE event until the official SDK consumes an event, or fail the case on a bounded deadline.
- Serve declared response statuses and selected headers without rewriting bodies. Leave acquisition and packaged plugin coverage unchanged.

## Capabilities

### Modified Capabilities

- `conformance-testing`: enforce incremental mounted replay while retaining independent request and outcome comparison.
