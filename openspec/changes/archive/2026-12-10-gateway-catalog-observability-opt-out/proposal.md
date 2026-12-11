## Why

A coding agent can record its own model usage while routing through a Grafana catalog. Without a way to opt out per request, the Gateway would record the same model call again.

## What Changes

- Add a catalog-writer setting, on by default, that lets clients opt out of Gateway customer model recording.
- Honor one exact CLI capture header on authenticated named-catalog inference, without changing routing or operator observations.
- Keep mode selection, client capture and delivery verification outside the Gateway.

## Capabilities

### Modified Capabilities

- `gateway-model-catalog-kind`: Store and edit the optional client opt-out policy on the existing catalog resource.
- `gateway-customer-telemetry`: Skip both customer model signals for eligible calls while keeping authorized routing counters.

## Impact

Updates the ModelCatalog schema and editor, Gateway request observation, and the catalog usage guide. No change to stock inference requests or responses.
