## Why

Required Gateway replay currently puts independent builds and all cases on the same critical path. Issue #1358 calls for a shared early build followed by parallel replay shards.

## What Changes

- Produce independent, same-candidate digest-checked archives for the plugin package and Gateway replay binaries.
- Run the planned replay shards as a matrix and use the existing required `conformance-test` check for the reconciled verdict.
- Keep direct conformance, harness assertions, recording freshness, Vertex, race, package validation, and release gates. Playwright sharding and splitting the plugin host suite are separate changes.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: Schedule shared artifact consumers and require replay reconciliation.
- `conformance-testing`: Run the full required replay inventory through shards without making replay a prerequisite for plugin retention.

## Impact

Build & Test gains independent early builds, a replay shard matrix and an updated aggregate. Eligible main pushes retain the same candidate and validated plugin artifacts.
