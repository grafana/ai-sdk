## Execution boundary

Select rows from the requested lane before touching the other lane's fixture tree or SDK pins. A plan binds each selected row to its actual executor and identity. The Gateway command receives row reports directly rather than reading a subordinate report back to rediscover which rows ran. The legacy ProviderWire entry point uses the same rows and lifecycle but keeps its standalone report.

The common lifecycle runs rows serially within a target, marks client invocation only at process spawn, retains the first failure stage and records evidence after comparison. Inventory reconciliation remains independent of result generation. The platform host still builds and mounts the actual plugin, uses separate ingress/native credentials, and opens a replay session per row. The Grafana container target still owns routes, startup admission and recovery, the Bedrock TLS/SigV4 boundary, and stack cleanup.

## Protocol and scenario boundary

ProviderWire invokes each SDK's existing stream orchestration. It does not dispatch individual tool turns; the Go comparator independently checks native request snapshots and SDK-produced stream artifacts against the pinned direct references.

Chat Completions and Messages each bind client launch, route, and native and SDK result comparison. They share the sequential loop over SDK calls, not the request or result shape. Continuations use IDs actually observed by that client; the parallel inbound scenarios return results in reverse order. ProviderWire retains its original result order. Official acquisition admission, content screening, recorder formats and authenticated credential roles are outside this execution seam.

## Extension cost

A new client for an existing inbound protocol adds a pinned SDK, a driver, and one registration for the protocol. A new inbound protocol needs its own fixture discovery/validation, driver routing and independent native and SDK checks; it reuses the selected-row lifecycle and uses the inbound exchange loop only if the protocol has the same continuation semantics. A new host needs its own preparation, routing, identity, policy checks and cleanup; it can reuse selected rows and invocation, rather than adding a branch to the SDK outcome comparisons.

## Evidence

The targeted witness comprises three existing recordings with two actual clients each. Disposable evidence mutations exercise native correlation, missing/extra requests, invocation, and lane isolation. The 330 ProviderWire and 30 inbound identities remain enumerated independently of what executes. A local platform host witness does not validate the Grafana package or its Linux container; replacement requires the complete mounted matrix on the appropriate hosts and the existing independent checks.
