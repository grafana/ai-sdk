# Proposal

## Why

A model step can start and then fail without producing `OnStepEnd`, leaving callers unable to close tracing or application state. Issue #628 requests the step-error callback available in the registered `ai@7.1.1` reference (`768cd3ac4d4940cfe989a32d48dd3701d2ab835e`).

## Discussion status

This draft publishes the proposal and decision analysis only. It is not ready for implementation or merge. Specification deltas and tasks remain pending the transport-contract decision; OpenSpec validation therefore reports the missing deltas. No behavior, API or contract is changed by this draft.

## What Changes

- Propose a shared `OnStepError` callback with the matching `OnStepStartState` and error, emitted once for a failed open step.
- Preserve successful/provider-error step completion; distinguish Stream cancellation (`OnAbort`) from Generate cancellation (`OnStepError`).
- Forward the callback through reusable Agent settings and retain the existing Go callback-composition convention.
- Resolve the provider transport-error contract before implementation: current `StreamResult` exposes only a parts channel, and adapters encode transport failures as `PartError`, which #628 explicitly excludes from step-error notification.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `functional-options`: shared step-error callback surface.
- `stream-text-lifecycle`: failed open-step notification and cancellation distinction.
- `agent-tool-loop`: settings and call callback composition for step errors.

## Impact

Root options, callback state, stream lifecycle and Agent merging. Full transport-error acceptance also requires a provider-contract decision and an inventory of adapters, middleware and wire boundaries. No implementation or API acceptance is implied by this proposal. Provider pins, recordings, UI wire shape and retry policy remain outside the proposed callback-only work; a transport-contract expansion must be reviewed before those boundaries change.
