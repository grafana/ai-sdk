## Why

Scripted provider payloads verify a test author's model of the adapter, not
whether official SDKs receive compatible behavior from authentic captures.

## What Changes

- Replace the first scripted Chat slice with offline replay of existing native
  Chat-compatible recordings.
- Generate SDK-visible and native-request expectations through a pinned
  official SDK against replay directly, not through the Gateway under test.
- Select eligible recordings without maintaining a second list of cases.
- Retain the independent ProviderWire and legacy Chat checks.

## Capabilities

### Modified Capabilities

- `conformance-testing`: recorded inbound evidence generation and replay.
- `gateway-openai-chat-completions-adapter`: row-level official SDK differential.

## Impact

Test harness and evidence only. No live calls, native fixture modifications,
production routing changes or replacement of the legacy command contracts.
