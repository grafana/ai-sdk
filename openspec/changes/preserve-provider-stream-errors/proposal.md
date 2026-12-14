# Proposal

## Why

Provider error events can carry retry and diagnostic information and can be followed by valid output. Go exposes some of this information, but type and code are not directly inspectable, and a single latched error conflates an observed error event with a failed call.

## What Changes

- Propose typed, origin-aware stream error details without changing how failed HTTP calls are classified.
- Propose separating error notification, stream consumption, and final call outcome. A subsequent valid finish can recover the call; close or failure without recovery retains the provider error.
- Define what the SDK retains and what UI and Gateway projections can safely disclose. Default policy never replays a handed-off stream.
- This change is an investigation and approval proposal only. It changes no Go code, fixtures, registered baseline, or active specification.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `api-call-error`: add inspectable structured stream error details and distinguish normalized events from failed calls and local failures.
- `stream-text-lifecycle`: separate per-event notification from final outcome, tool eligibility, and collected results.

## Impact

After approval, the provider adapters, provider error and stream serializers, StreamText and its GenerateText/Agent collectors, and the provider-parts conformance comparator would change. **BREAKING (proposed)**: a recovered error event would remain observable without causing `Err()` or a collecting call to fail. Gateway commitment, default retry/fallback, and public wire projection are not part of that change. Any Gateway-visible contract change requires separate approval.
