## Why

ProviderWire comparison exercises one Gateway boundary. It does not show whether an official vendor SDK can consume the mounted public API or whether the Gateway translates the request correctly.

## What Changes

- Add a Gateway conformance entry point with independent ProviderWire and inbound API evidence, row selection and reconciliation.
- Exercise the same synthetic Chat Completions stream through the mounted platform test host with both pinned OpenAI SDKs, asserting the native Responses request separately.
- Start an assertion-level ledger for the legacy Chat command contracts. The legacy task, direct conformance and ProviderWire requirements remain in force.

## Capabilities

### Modified Capabilities

- `conformance-testing`: inbound API inventory, evidence and failure reporting.
- `gateway-openai-chat-completions-adapter`: identify separately reported mounted official-client evidence.

## Impact

Test infrastructure and documentation only. No product behavior, recorded fixtures, parity pins or required CI jobs change.
