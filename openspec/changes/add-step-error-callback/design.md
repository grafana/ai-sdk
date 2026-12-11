# Design — blocked before implementation

## Context

See proposal.md for motivation. This is a decision handoff, not an accepted design or implementation-ready change. Main is `ae29448558eaaa24d09f7c9247cc5479ae7469c8`; the registered reference is `ai@7.1.1` at `768cd3ac4d4940cfe989a32d48dd3701d2ab835e`.

Verified source:

- Upstream `packages/ai/src/generate-text/stream-text.ts:1667-1690` tracks an open step and clears it before notifying, suppressing notification on abort. Its stream-reader error path (`2180-2186`) reports a thrown stream failure separately from provider error parts. Startup/continuation setup errors notify before the call error (`3779-3784`).
- Upstream `generate-text.ts:1967-1972` reports a failed open step even on abort/timeout. `stream-text.test.ts:4503-4786` covers empty streams, startup and transport failures, aborts, successful steps and exhausted retry error-parts.
- Go `provider/stream_part.go:357-361` exposes a channel, request and response, with no terminal transport error channel/accessor.
- OpenAI `providers/openai/convert_stream.go:61-77` converts both recoverable provider frames and transport failures to `PartError`; Anthropic `providers/anthropic/model.go:456-458` also emits `PartError` for either kind.
- Go `streamtext.go:1359-1386` treats every `PartError` as a terminated provider error, retains the step and later invokes `OnStepEnd`. No reliable cross-provider origin discriminator survives this boundary.
- `GenerateText` collects StreamText; Agent Generate has its own stream-config conversion. Both need an explicit generation-mode distinction for abort handling.
- Issue #209 remains open. Go currently retries setup errors only; established-stream retry behavior must not be added implicitly here.

## Goals / Non-Goals

**Goal:** identify a callback design that can satisfy all #628 acceptance cases, including transport failure without conflating provider error parts.

**Non-goals:** silently change provider stream semantics, infer origin from retryability or error text, add stream retries, or claim a subset implementation closes #628.

## Decisions

Implementation is blocked on the transport contract below. Do not create behavioral deltas or implementation tasks that assume one option has been approved.

Candidate callback shape once the dependency is resolved: `OnStepError(func(OnStepErrorState))`, with `OnStepStartState` embedded and an `Error error` field. Track an open step from the same boundary that fires OnStepStart, clear it before calling OnStepEnd or OnStepError, and notify exactly once. Set an internal generation-mode flag for GenerateText and Agent.Generate so aborts notify only for open steps. Failed pre-step validation/preparation must not invent a step start. Preserve the Go Agent settings-then-call callback merge convention and document that upstream only exposes the step-error callback at settings level.

### Material decision required: transport failure representation

1. **Explicit stream termination channel/accessor.** Add an out-of-band terminal-error mechanism to `provider.StreamResult`; adapters use it only for failures of stream transport/processing, and provider error events remain `PartError`. This can express the upstream distinction directly. It requires lifecycle/ownership guarantees, propagation through wrappers and fallback, adapter migration and a decision at ProviderWire boundaries. Recommended direction for investigation; no field or signature selected.
2. **Explicit internal origin marker on stream errors.** Carry a dedicated transport-origin discriminator through stream parts. This minimizes some orchestration changes but introduces a Go-specific distinction to a wire-mirrored type, with preservation and interoperability requirements across middleware and wire adapters. It still needs a deliberate contract; it is not a safe heuristic.
3. **Callback-only subset.** Implement startup/empty-stream/continuation/Generate-abort callbacks while deferring transport failures. This is smaller but does not fulfill #628. It requires explicitly accepted scope separation and an actionable follow-up, not a claim that the issue is resolved.

Do not use `APICallError.IsRetryable`, status zero or a populated cause as an origin marker: provider errors can share these properties, and callers can construct them.

## Risks / Trade-offs

- [Transport-origin loss] → Resolve the provider contract before implementing acceptance tests that would fabricate a distinction unavailable to real adapters.
- [Cancellation double notification] → One open-step state, cleared before callbacks; test callback-triggered cancellation and cancellation after completed steps.
- [Attempt errors mistaken for final errors] → Keep current setup retries; notify only when retryWithExponentialBackoff returns its final error. Revisit established-stream retries with #209.
- [Partial implementation presented as full parity] → Keep the change incomplete and unpublished, with no fix/close claim.

## Validation plan after decision

Add red/green tests for startup failure, empty administrative stream, real adapter transport failure after partial output, provider error parts, second-step failure, success, cancellation and timeout across StreamText, GenerateText and both Agent methods. Assert state identity, callback order and exactly-once behavior; retain existing wire chunks unless a separately designed contract changes them. Run root/provider race tests, required parity checks and cross-language tests for any changed wire behavior. Use synthetic HTTP/unit scenarios openly; do not invent recorded provider fixtures.
