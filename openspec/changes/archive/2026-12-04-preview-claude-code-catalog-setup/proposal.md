## Why

The coding-agent picker shows where a saved catalog lives, but a developer still
needs the right CLI settings and a terminal credential to try it. Browser
access and model discovery cannot establish either terminal permissions or
successful inference.

## What changes

Show a source-backed Claude Code setup preview for one selected saved catalog
and model. Provide a copyable access request, a temporary shell launch and a
small, manual inference check. Keep the bearer local and explain the limited
proof a successful reply provides. Keep setup unavailable on Grafana Cloud
until saved catalog keys are usable there.

## Capabilities

- `gateway-catalog-management`: Claude Code setup preview for a saved catalog.

## Impact

Grafana plugin frontend, browser and shell tests, and Gateway documentation.
No new routes, credentials, provider behavior, stock-client verification or
agent observability setup.
