## Why

Catalog invokers need a way to set up a coding agent without learning the Gateway's routes or asking an administrator to issue a credential.

## What Changes

- Add a Preview page to choose an agent and catalog, create or supply a credential, and copy the configuration for Claude Code.
- Show the signed-in user's key metadata and let them replace or revoke the key.
- Explain missing access and support manual setup where the Gateway cannot issue a key.

## Capabilities

### New Capabilities

- `gateway-connect-coding-agent`: Browser-guided setup and key management for coding agents using a stack catalog.

### Modified Capabilities

None.

## Impact

Gateway plugin navigation and UI, mounted frontend tests, and user documentation. No change to key issuance, catalog routing, or provider APIs.
