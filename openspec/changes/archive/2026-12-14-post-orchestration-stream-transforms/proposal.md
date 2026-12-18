# Proposal

## Why

Applications can rewrite raw provider events, but cannot apply the same policy to text, local tool results, and other parts after orchestration. Filtering the final SSE response alone leaves the SDK result, callbacks, and next model prompt out of sync with what the client sees.

## What Changes

- Add an opt-in, ordered transform pipeline to `StreamText` and agent streaming. Transformed parts feed the result, callbacks, structured output, continuation history, and UI stream.
- Define graceful transform stop, ordered flush, and error and cancellation behavior without replaying tool execution.
- Provide optional smoothing for text and reasoning deltas without changing their assembled content.
- Leave raw provider middleware, unary generation, and calls without transforms unchanged.

## Capabilities

### New Capabilities

- `stream-text-transforms`: Post-orchestration transformations, transformed recording, controlled termination, and content-preserving smoothing.

### Modified Capabilities

None. The new capability applies only when explicitly enabled.

## Impact

Core streaming and its documentation, deterministic core tests, and schema-parsed UI integration tests. No new wire types or provider dependencies.
