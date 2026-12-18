# Proposal

## Why

Customer telemetry has cache and delivery contracts, but the host needs a verified settings source for destination metadata and product eligibility.

## What changes

- Read AgentO11y App Platform settings using the Gateway service identity scoped to the authorized stack.
- Apply the host's trusted origins and versioned credential references to the signal mappings.
- Publish the two validated snapshots together through the existing controller so a refresh uses one settings observation.

## Capabilities

### Modified capabilities

- `gateway-customer-telemetry` gains a settings resolver and paired source reads.

## Impact

The change adds internal Gateway composition. Production activation, ingestion credentials, exporters and recorders are follow-up work.
