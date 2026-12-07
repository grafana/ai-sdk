## Why

A stack administrator can see one catalog invocation in a ProviderWire response but cannot measure how often its primary fails or identify the serving candidate on a generation.

## What Changes

- Count observed catalog invocations, candidate decisions and invocations that reached fallback in the customer's metric pipeline.
- Identify the selected candidate on the customer's metadata-only generation.
- Bound customer dimensions and preserve the operator's independent observation policy.

## Capabilities

### Modified Capabilities

- `gateway-customer-telemetry` gains catalog outcome measurements and serving-candidate attribution.

## Impact

Gateway customer recording, metric Views and documentation change. The routing algorithm and client protocols retain their existing behavior.
