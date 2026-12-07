## Why

The coding-agent picker shows where a saved catalog lives, but a developer still
needs the right CLI settings and a terminal credential to try it. Browser
access and model discovery cannot establish either terminal permissions or
successful inference.

## What changes

Show a source-backed Claude Code preview for one saved catalog with an optional
model override. Put a copyable access request and a temporary shell launch on
one step, and a small manual inference check on the next. Keep the bearer
local and explain the limited proof a successful reply provides. Hold back
launch in Cloud-style namespaces pending support for saved catalog keys.

## Capabilities

- `gateway-catalog-management`: Claude Code setup preview for a saved catalog.

## Impact

Grafana plugin frontend, browser and shell tests, and Gateway documentation.
No new routes, credentials, provider behavior, stock-client verification or
agent observability setup.
