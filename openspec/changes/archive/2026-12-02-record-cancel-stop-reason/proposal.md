# Proposal

## Why

Recording stores `ctx.Err()` as the call error whenever a request context ends before a `finish`. A consumer whose users routinely stop turns then sees every stop as a failed generation: the exported `call_error`, the span status and the `error.type` metrics all report an error, and error-rate alerts and error-selecting evaluation rules count expected stops. `ctx.Err()` is always `context.Canceled`, so a consumer cannot separate a user stop from a shutdown or a lost client after the fact. Only the cancellation cause, which recording never reads, carries that distinction.

## What Changes

- `RecordingOptions` gains `CancelStopReason func(cause error) string`. When the request context has ended and recording would otherwise use the cancellation as the call error, recording passes `context.Cause(ctx)` to it. A non-empty result records the generation with that stop reason and no call error.
- It applies to a stream that ends before any `finish`, a stream that fails to open, and a generate call that fails, each only after the context has ended.
- Nil, an empty result or a panicking classifier keep the cancellation as the call error, so behavior is unchanged by default.
- Package documentation and the Agent Observability middleware guide describe the option.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `agent-observability-middleware`: recording options gain the cancellation stop-reason classifier, and cancellation precedence names its exception.

## Impact

- **Code:** `middleware/agentobservability` options and recording.
- **APIs:** one new optional field in `RecordingOptions`; a minor release of the module. No behavior change when the field is nil.
- **Docs:** `docs/middleware/agent-observability.md`.
- **Parity:** not parity-sensitive. The middleware is Grafana-owned with no upstream counterpart; no stream part, chunk or provider request changes.

## Non-goals

A built-in stop-reason vocabulary for cancellation, classification of provider errors, and changes to logger or Prometheus cancellation handling.
