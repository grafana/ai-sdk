# Proposal

## Why

The last model finish reason does not explain why the orchestration stopped. Issue #977 requests the upstream `stoppedBy` contract so callers can distinguish a final answer, a step limit, a client tool waiting for a result, and a pending approval.

## What Changes

- Add a typed `StoppedBy` enum to stream finish events, generated results, and the existing `OnFinish` callback.
- Add a blocking `StreamTextResult.StoppedBy() (StoppedBy, error)` accessor; an aborted invocation returns no cause and its cancellation error.
- Classify stops using the pinned upstream precedence, including automatic approvals and interrupted model calls.
- Preserve the same contract for Agent results, which already reuse the core result types.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `stream-text-lifecycle`: expose the orchestration stop cause and exclude aborted invocations from normal completion.

## Impact

Root orchestration, result APIs, lifecycle callbacks, godoc, and focused tests. No dependency, provider protocol, or UI message chunk changes. Steering (#629) and deferred provider continuation remain outside scope; automatic denial behavior from #909 is already on main.
