## Why

Pi users need the catalog endpoint, the Grafana credential, and model IDs in Pi's own configuration. The Connect coding agent page already has this information and manages one key for all agents.

## What Changes

- Enable Pi in the agent chooser and offer copyable `models.json` and a separate token export for the selected catalog.
- Explain how to start Pi and how to add a served model ID manually when a catalog has no configured models.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-connect-coding-agent`: Offer stock Pi setup through the existing Chat Completions endpoint.

## Impact

Gateway frontend and coding-agent guide only. Key scope, catalog routes and deployment requirements stay unchanged.
