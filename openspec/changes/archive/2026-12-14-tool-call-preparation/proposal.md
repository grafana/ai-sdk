# Proposal

## Why

Applications cannot prioritize tool definitions in provider requests or correct model-generated tool inputs before the SDK publishes and executes them.

## What Changes

- Allow a partial tool order at call level and as a per-step override without changing alphabetical defaults.
- Add an opt-in repair callback for invalid or unavailable calls and a per-tool refinement callback for validated inputs.
- Share preparation across streaming, generation, and tool-loop agents.

## Capabilities

### New Capabilities

- `tool-call-preparation`: Ordering provider tool definitions and preparing final inputs for model-generated tool calls.

### Modified Capabilities

None.

## Impact

Adds core generation options and a `PrepareStep` override. No provider or Gateway API changes are required.
