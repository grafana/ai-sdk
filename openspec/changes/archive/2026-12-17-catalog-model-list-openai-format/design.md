## Context

The route already shares the stack-catalog lister with catalog `config`, returning configured models, aliases and eligible discovered IDs without additional upstream listing.

The registered Vercel reference (`2c6308e7`) exposes `@ai-sdk/gateway` 4.0.167 discovery through `/config` and has no runtime List Models call in `@ai-sdk/openai-compatible` 3.0.105. This is inbound Gateway client compatibility, not a change to ProviderWire or a provider's outbound protocol.

## Decisions

- Negotiate on presence of the case-insensitive `anthropic-version` header. Anthropic clients send it; OpenAI SDKs don't. Both can use bearer credentials, so authentication does not select the format. Do not interpret the header value.
- For OpenAI, encode all effective IDs in ascending order. Ignore queries instead of slicing the result. Use Unix epoch (`created: 0`) for unknown creation time and identify the catalog server in `owned_by`: routes and aliases can represent several vendors.
- Preserve the access decision, error writer, route telemetry, and no-store policy. Add `Vary: Anthropic-Version` to distinguish the representations. Do not add routes or probe providers for metadata.
