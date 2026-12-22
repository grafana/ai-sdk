## Why

A Chat, Responses or Messages call to an `openai-compatible` provider returns `grafana.warnings` with a `deprecated` entry for the provider-options key `openai-compatible`, although the client sent no provider options. The Gateway writes its own native defaults (storage, strictness, parallel tool calls) under the target's provider name, and the compatible provider warns when that key is written with `-` or `_`. A provider with no `providerName` is named `openai-compatible` by the provider itself, so every default-named compatible backend is affected, as is any `providerName` such as `custom-vendor`.

## What Changes

- Add `Target.CompatibleNamespace`: the provider name before the first `.`, trimmed and written in camelCase, or `openaiCompatible` when the name is empty. The three adapters write their compatible-target defaults under it.
- Configuration rejects a `providerName` whose camelCase key is the host's `gateway` control namespace, such as `gateway-` or `gateway_`, because the Gateway would otherwise write its defaults under the control namespace and the host would refuse every call.
- A compatible provider reads that key without a warning. Option values are unchanged, and the provider already reads both spellings.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-openai-chat-completions-adapter`: the compatible-target translation names the camelCase option key.
- `gateway-provider-configuration`: the reserved provider name check covers names that become the control namespace in camelCase.

## Impact

- `ai-gateway/internal/execution/translate.go` and the three translators in `ai-gateway/openai/chatcompletions`, `ai-gateway/openai/responses` and `ai-gateway/anthropic/messages`, plus tests.
- A compatible provider named `custom-vendor` now receives its defaults under `customVendor`. The provider reads both keys, so the request body is unchanged.
- Not covered: Responses and Messages share the helper and have table tests, but only Chat has an end-to-end test against the real provider.
