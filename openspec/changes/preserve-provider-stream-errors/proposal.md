# Proposal

## Why

Provider error events can carry retry and diagnostic information and can be followed by valid output. Go exposes some of this information, but type and code are not directly inspectable, and a single latched error conflates an observed error event with a failed call.

## What Changes

- Propose typed, origin-aware stream error details without changing how failed HTTP calls are classified.
- Propose separating error notification, stream consumption, and final call outcome. A subsequent valid finish can recover the call; a native failed finish or fatal stream failure cannot, regardless of the mapped finish reason.
- Define what the SDK retains and what UI and Gateway projections can safely disclose. Default policy never replays a handed-off stream.
- This change is an investigation and approval proposal only. It changes no Go code, fixtures, registered baseline, or active specification.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `api-call-error`: add inspectable structured stream error details and distinguish normalized events from failed calls and local failures.
- `stream-text-lifecycle`: separate per-event notification from final outcome, tool eligibility, and collected results.

## Impact

After approval, the provider adapters, provider error and stream serializers, StreamText and its GenerateText/Agent collectors, and the provider-parts conformance comparator would change. **BREAKING (proposed)**: a recovered error event would remain observable without causing `Err()` or a collecting call to fail. Default retry/fallback, Gateway commitment, and public wire behavior are not targets of this design. Approval is needed for the shared transport-failure contract and any Gateway-visible difference from normalization.
