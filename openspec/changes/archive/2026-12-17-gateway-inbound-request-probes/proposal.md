## Why

Mounted replay builds history from projected tool calls. That verifies the fixture continuation but does not prove a client can send the official SDK's returned objects back unchanged, or use fields in the native request contract.

## What Changes

- Probe each recorded Chat Completions and Messages continuation against Gateway with history from the pinned SDK.
- Exercise native request fields and verify whether Gateway forwards their mapped meaning, accepts them without applying it, or rejects them before provider execution.
- Track known defects separately from documented support boundaries.

## Capabilities

### Modified Capabilities

- `conformance-testing`: Request-only probes in the existing mounted recorded inbound lane.

## Impact

The probes reuse loopback replay and require no live traffic, changes to acquisitions, or additional CI jobs. Responses is not part of this recorded inbound stack.
