## Why

Authenticated inference already has stack attribution and lazy delivery. Customers need that path to record the first eligible model call without configuring their client for telemetry.

## What Changes

Connect the logical model observer to the settings controller and generation middleware for unary and streaming requests. Record a metadata-only generation on its canonical span and route model measurements through their own gate.

## Capabilities

### Modified Capabilities

- `gateway-customer-telemetry` gains a request-scoped generation producer on the shared inference path.

## Impact

The Gateway owns authorization, sampling and exporter lifetimes. ProviderWire and native client protocols retain their registered contracts.
