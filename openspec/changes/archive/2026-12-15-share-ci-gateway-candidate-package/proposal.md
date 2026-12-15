# Share the CI Gateway candidate package

## Why

The plugin and ProviderWire jobs independently build the same frontend and two Linux backends, then test different bytes. Sharing one validated build removes redundant work and gives both gates attributable evidence without waiting for Playwright.

## What Changes

- Build one short-lived CI candidate package per eligible workflow attempt and verify it before packaged ProviderWire replay and plugin end-to-end tests.
- Keep direct, harness, Vertex, packaged, inbound and plugin checks mandatory, without putting conformance on the path to plugin artifact retention.
- Retain the final validated package only for eligible canonical main pushes, under the existing gate and name.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: exact candidate package identity and fail-closed reuse.
- `gateway-plugin-packaging`: distinguish the short-lived internal handoff from the validated package.

## Impact

CI orchestration and package verification only. No change to the local build, Gateway protocol, replay inventories, Go release authorization or Cloud publication.
