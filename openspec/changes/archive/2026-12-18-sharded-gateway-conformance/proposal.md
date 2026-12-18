## Why

Required Gateway replays run sequentially across two CI jobs. As the replay inventory grows, the wall time grows with it. Issue #1358 calls for a single sharded inventory and a verdict based on complete execution.

## What Changes

- Define one required inventory for packaged ProviderWire, recorded Chat and Messages, and the registered Responses success and terminal cases.
- Add deterministic duration-balanced shards and independently reconcile their reports.
- Keep manual replay selections and current CI gates unchanged in this change. The workflow rollout, replay lane concurrency, and package build topology are separate changes.

## Capabilities

### Modified Capabilities

- `conformance-testing`: Plan, execute, and reconcile required replay shards.

## Impact

The conformance harness gains a shard execution and aggregation interface. Provider recordings, SDK assertions, and wire behavior stay unchanged.
