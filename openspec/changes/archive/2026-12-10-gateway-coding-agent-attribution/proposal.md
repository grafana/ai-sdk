## Why

Gateway customer remote write records model calls but cannot group calls from coding agents into sessions or attribute their usage to a key owner.

## What Changes

- Group authorized named-catalog inference with valid Claude Code, OpenCode or Pi session evidence without exporting the native ID.
- Add best-effort account-name owner attribution for Cloud coding-agent service accounts.
- Explicitly revise the metadata-only customer profile; keep inference, content capture and operator signals unchanged.

## Capabilities

### Modified Capabilities

- `gateway-customer-telemetry`: coding-agent session and owner projection and bounded token dimensions.
- `gateway-anthropic-messages-adapter`: distinguish private raw hints from derived customer observations.
- `gateway-coding-agent-keys`: document the account-name attribution boundary.

## Impact

Private Gateway ingress, customer generation and metric exports, and Gateway documentation. No changes to agent setup, catalog schema, provider calls or public AI SDK protocols.
