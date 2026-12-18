## Why

The required race check takes 7–8.5 minutes on ordinary main pushes and becomes a critical path as the conformance jobs split (#1358). Run independent race workloads concurrently without changing which tests block the existing check.

## What Changes

- Split the short race tests by module and Gateway package and give the official Gateway contracts their own matrix entry.
- Require complete, non-overlapping short-test package coverage and keep the existing `race` gate.
- Keep build caching, but disable Go test result reuse for these checks.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: Partition required race work while preserving its check identity and event selection.

## Impact

CI scheduling and build-cache keys change. Gateway runtime, module releases and publication policy are unchanged.
