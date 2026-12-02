## Context

`runStreamTee` records `ctx.Err()` as the call error when the request context ends before a `PartFinish`, and the generate and stream-open paths record the returned error. agento11y derives the exported `call_error`, the span status and the `error.type` metric attribute from that call error alone. `ctx.Err()` is `context.Canceled` for every cancellation, so the only signal that separates an expected stop from a failure is `context.Cause`, which recording never reads. The middleware has no upstream counterpart.

## Goals / Non-Goals

**Goals:** Let a consumer mark the cancellations it initiated as non-errors, with a stop reason it chooses, without changing behavior for consumers that don't opt in.

**Non-Goals:** A built-in cancellation vocabulary, classifying provider errors, changing logger or Prometheus cancellation handling, or changing behavior after a `PartFinish`.

## Decisions

The option is `RecordingOptions.CancelStopReason func(cause error) string`. Recording reads `context.Cause(ctx)` itself, so consumers classify their own sentinel errors with `errors.Is` and never depend on recorder internals. Returning a string rather than a bool lets each consumer keep its own stop-reason vocabulary, such as `cancelled`. The same classifier-shaped hook already exists as `IsDenied` in the logger and Prometheus middlewares.

The classifier is consulted only once the context has ended, so an error on a live context is never reclassified. It reads the cause from the request context, so `ContextProvidedOnly`, which hides context values from recording, doesn't affect classification.

A classified cancellation removes only the cancellation from the call error. A `PartError` observed earlier in the stream stays the call error, so a provider failure followed by a user stop still counts as a failure.

A panicking classifier is recovered and treated as an empty result, keeping the call error. This matches `GenerationFilter`, which also fails open without reporting through `OnRecordError`.

## Risks / Trade-offs

- A consumer can hide real failures by classifying broad causes → the option documents that only consumer-initiated cancellations belong there, and the default is unchanged.
- Generations stopped before any output are now exported without a call error → they carry the stop reason, so evaluators and dashboards can filter on it.

## Migration Plan

Additive optional field. No state migration. Leaving the field nil, or reverting, restores the previous behavior.

## Open Questions

None.
