## Why

A catalog judge can export its own inference into the stack it grades. A broad online evaluation rule can then match that generation.

## What Changes

Exclude stack catalog calls from the dedicated judge service from customer telemetry.

## Capabilities

### Modified Capabilities

- `gateway-customer-telemetry`

## Impact

Cloud hosts enabling judges must configure their verified service identity.
