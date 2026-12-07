# Proposal

## Why

After connecting Claude Code to a saved catalog, developers can benefit from seeing what their local tools actually did and how long they took. They need a clear way to opt in without changing where or how Claude sends inference requests.

## What Changes

- Keep the direct Claude Code instructions complete and offer one collapsed Agent Observability preview on Check, with or without a model override.
- Link to Agent Observability setup on the current Grafana stack, recommend metadata-only capture, and explain how to continue with an existing setup or skip the handoff.
- Leave installation, capture, destinations and write credentials with Agent Observability. Do not infer installation, successful inference, or session delivery from an open setup page.

## Capabilities

### Modified Capabilities

- `gateway-catalog-management`: offer a stack-local, optional Agent Observability handoff after the manual Check instructions.

## Impact

The change affects the Connect coding agents page and its tests. It adds no backend, catalog schema, inference API, permissions, credentials, or third-party dependencies.
