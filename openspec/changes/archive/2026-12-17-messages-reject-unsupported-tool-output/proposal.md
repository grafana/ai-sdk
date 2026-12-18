## Why

Messages clients can receive provider-native tool actions as ordinary client function calls. A client may then try to execute work it did not offer or that the provider already owns.

## What Changes

Only project calls for function tools declared in the current Messages request. Reject provider-owned calls and non-JSON tool-input streams before emitting their tool block. Preserve ordinary client function calls and leave ProviderWire and native tool conversion unchanged.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Enforce the client function boundary on output.
