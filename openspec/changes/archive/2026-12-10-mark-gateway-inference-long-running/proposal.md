## Why

Grafana's 60-second route timeout can end inference before a model returns a result. Grafana 13.4 supports per-operation opt-out, and the Gateway now has its own absolute execution budget.

## What Changes

- Opt the six namespace and model-catalog inference POST operations out of the Grafana 13.4+ route timeout, for both unary and streaming calls.
- Keep the route paths, declared permissions, Gateway execution budget, and older-host behavior unchanged.
- Model the opt-out in command tests and document the version and restart boundaries.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-plugin-host`: Declare long-running inference operations and verify host-version behavior separately from the test host.
- `gateway-resource-policy`: Describe the effective inference deadline and its ownership.

## Impact

Gateway app manifest, test host and command coverage, and Gateway operator documentation. No adapter protocol or app-sdk dependency changes.
