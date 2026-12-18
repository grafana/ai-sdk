# Proposal

## Why

Filtering an error notification must not erase a failure that already prevents a stream run from succeeding. Downstream pacing also must not consume the timeout intended for waiting on model output.

## What Changes

- Specify which diagnostic sources decide invocation outcomes and which are filterable notifications.
- Preserve initial system-role validation on a startup stop without running user converters.
- Exclude synchronous transform processing from model-output stall budgets while preserving timeout accounting during provider waits.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `stream-text-transforms`: Separate notification filtering from outcome finality.
- `timeout`: Define provider-wait accounting for streams with transforms.

## Impact

StreamText and agent streaming internals. No public API or UI chunk schema changes.
