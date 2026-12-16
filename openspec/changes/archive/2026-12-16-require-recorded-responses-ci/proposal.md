## Why

The first mounted Responses increment (#1246) compares six authentic offline cases but ordinary candidate-source CI does not run them. Make these cases a required regression check without changing the other Gateway inventories.

## What Changes

- Require a separate six-row Responses replay in the existing Gateway conformance job for eligible PR, main, and merge-group candidates.
- Verify results against a committed expected inventory, and publish separate sanitized, candidate-attributable evidence.
- Keep the loopback TLS test build scoped to this replay; do not change recordings, client pins, or runtime routes.

## Capabilities

### Modified Capabilities

- `conformance-testing`: require recorded Responses replay in normal candidate-source CI without changing ordinary Chat, Messages, or ProviderWire selections.

## Impact

Build & Test workflow, Gateway conformance evidence and documentation. No live provider access, new hosted job, or production compatibility claim.
