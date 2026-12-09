## Why

Maintainers can verify a Gateway build in dev and promote the same version to ops, but there is no gated way to make that version available in the production plugin catalog.

## What Changes

- Add a production catalog workflow for a specific `main` commit that has passed source CI and ops publication.
- Record the promoted commit in ops run metadata so later promotion can verify the right publication even when the head of `main` has moved.
- Keep production publication separate from requesting or applying a deployment pin.

## Capabilities

### Modified Capabilities

- `gateway-plugin-publication`: Add manual production publication and document the evidence, scope and deployment boundary.
- `gateway-plugin-packaging`: Bind source attribution to the checked-out SHA for commit-suffixed CI packages.

## Impact

Gateway release workflows, publication gate and maintainer documentation. The existing package format is unchanged. No Gateway API, runtime configuration or deployment automation changes.
