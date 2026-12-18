## Why

Catalog model discovery serves only the Anthropic List Models format. OpenAI clients calling the same `GET v1/models` path need the OpenAI format to discover catalog IDs.

## What Changes

- Return the Anthropic model list when the request has an `anthropic-version` header, and the unpaginated OpenAI model list otherwise.
- Keep catalog scope, access decisions, error documents, inventory, and telemetry unchanged. Both formats list the same IDs, including aliases.
- Leave coding-agent configuration and upstream provider listing unchanged.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: negotiate the catalog model-list format and define the OpenAI representation.
- `gateway-configured-discovery`: specify that both representations use the same catalog inventory as `config`.

## Impact

OpenAI SDKs can use their normal List Models call with the catalog base URL. Stock Anthropic clients already send the version header; a headerless caller relying on the Anthropic response must add it.
