## Why

ProviderWire calls using operator-configured OpenAI or Bedrock Mantle credentials can omit `store` and inherit the provider's storage-enabled default. The Gateway must not enable provider response storage under operator credentials by default or at a caller's request.

## What Changes

- Send explicit `store: false` whenever an operator-configured OpenAI or Bedrock Mantle Responses candidate is invoked.
- Reject explicit ProviderWire opt-in under operator credentials and name the `store` field in the existing Chat Completions refusal.
- Leave the inbound Responses adapter, BYOK and saved stack catalog storage behavior, and standalone SDK providers unchanged.

## Capabilities

### Modified Capabilities

- `gateway-provider-configuration`: apply the operator-owned policy to Responses requests.
- `gateway-openai-chat-completions-adapter`: identify the storage field in the existing refusal.

## Impact

Gateway inference through the namespace routes. Configured callers that explicitly enabled response storage must send stateless history instead. Fixes [#1281](https://github.com/grafana/ai-sdk/issues/1281).
