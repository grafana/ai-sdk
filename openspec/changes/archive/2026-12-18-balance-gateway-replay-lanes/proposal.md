## Why

Packaged runs were faster with six lanes, but each client saturated a different set of lanes and each control operation spawned a new tunnel process.

## What Changes

- Spread each client across all replay lanes.
- Use pooled authenticated loopback connections for sidecar control without changing the isolated network.

## Capabilities

### Modified Capabilities

- `conformance-testing`: balanced packaged replay with reusable sidecar control.

## Impact

No fixture, request comparison, inventory, plugin, or CI gate changes. Part of #1358.
