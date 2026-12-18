## Why

Independent cumulative exporters can interleave values for one customer series. Adding process identities to the exported labels increases series count with replica churn. When the last provider exits, a committed observation also needs a path to the receiver.

## What Changes

- Commit per-provider increments to a shared store and publish cumulative OTLP snapshots independently of provider lifetimes.
- Distribute destinations across a stable set of logical shards with renewable ownership.
- Select a store according to the host and keep failure of the shared store isolated to customer metrics.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-customer-telemetry` changes the publication lifecycle and host configuration for authorized model metrics.

## Impact

The Gateway owns bounded background work and a database pool in shared mode. Operators provision the schema and coordinate cutover across replicas. No provider protocol, model response, trace profile or operator scrape change.

## Non-goals

No deployment, introduction of self-hosted customer credentials, durable capture before collection or exactly-once claim for HTTP.
