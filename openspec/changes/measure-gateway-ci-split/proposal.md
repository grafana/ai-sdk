## Why

Packaged ProviderWire and recorded inbound conformance run in series and are usually on the CI critical path. Historical timings estimate an opportunity but cannot measure scheduling and duplicated runner setup.

## What Changes

- Add a temporary, branch-only timing trial that compares the existing serial schedule with an independent recorded inbound job on a fixed candidate.
- Gate each arm on direct conformance and exact, same-run evidence for the full packaged and inbound inventories. Publish only body-free row indices.
- Do not change the default workflow, required checks, release artifacts, test coverage, or provider, auth, and isolation policies.

## Capabilities

### Modified Capabilities

- `conformance-testing`: provide an isolated measurement path that preserves conformance evidence.

## Impact

The trial consumes a bounded number of GitHub-hosted runner slots and uploads small per-lane artifacts. Production CI and conformance inputs are unchanged.
