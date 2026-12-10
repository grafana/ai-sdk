## Why

OpenCode users need to configure a stored Gateway model catalog without translating its URL, model IDs, and credential by hand.

## What Changes

- Offer OpenCode on Connect coding agent and provide a copyable configuration and separate token export.
- Fill the configuration with the selected catalog's configured models and explain how to add a model manually when none are listed.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-connect-coding-agent`: Add OpenCode setup without changing credential management.

## Impact

Gateway frontend and setup guide only. No backend routes, dependencies, or credential changes.
