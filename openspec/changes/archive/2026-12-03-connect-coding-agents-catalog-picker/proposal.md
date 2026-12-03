## Why

Developers need one place in the Grafana app to find a saved catalog and the
model names that it exposes, without opening a catalog editor.

## What changes

Add a read-only coding-agent selection page. It reports discovery limits and
agent availability; it does not connect agents, issue credentials or run models.

## Capabilities

- `gateway-catalog-management`: Role-aware coding-agent catalog selection.

## Impact

Grafana plugin frontend, browser and unit tests, and Gateway architecture docs.
No changes to backend routes, authorization, provider execution or upstream
wire behavior.
