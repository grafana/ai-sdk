# Proposal

## Why

A transform can request graceful stop or fail while stream processing is still active. Source deadlines, hook cancellation, and result collection must preserve the distinction between those outcomes.

## What Changes

- Keep downstream emission alive after graceful stop, release hooks after transform failure, and report incomplete collection without fabricating stream events or recorded steps.
- Clarify that supplied terminal parts complete an open model step, not a model step manufactured before the first call.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `stream-text-transforms`: Clarify which steps a stopping transform can finish.

## Impact

StreamText and agent streaming internals. No public API or wire schema changes.
