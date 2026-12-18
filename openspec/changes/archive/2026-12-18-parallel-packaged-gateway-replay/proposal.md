## Why

Packaged replay covers every fixture and client, but sequential rows and builds put Gateway conformance on the critical path.

## What Changes

- Isolate packaged provider replay into configurable lanes and execute them concurrently inside one Grafana stack.
- Build only the selected Grafana architecture for replay; keep the full plugin package build unchanged.
- Overlap independent preparation and checks in the same CI job, retaining the full inventory and existing gates.

## Capabilities

### Modified Capabilities

- `conformance-testing`: concurrent packaged replay with independent native endpoints and bounded diagnostics.

## Impact

No API, provider fixture, release build, or CI topology changes. Part of #1358.
