# Proposal

## Why

Custom AI Gateway distributions can build their own backend command, but the notice packager assumes the shipped command and the checkout's frontend output. Reusing the packager keeps dependency and source attribution consistent without making it responsible for building or publishing another distribution.

## What Changes

- Let a distribution run the existing notice packager on its built frontend and backend binaries, supplying both source revisions.
- Inventory the Go modules in each binary and resolve frontend licenses from the actual installed paths referenced by its source maps.
- Preserve the shipped plugin's build entrypoint, output layout and source-revision format.

## Capabilities

### Modified Capabilities

- `gateway-plugin-packaging`: license and source attribution for a custom distribution's built package.

## Impact

The Gateway's packaging script and its documentation and tests. No changes to the plugin runtime, build orchestration or publication workflows.
