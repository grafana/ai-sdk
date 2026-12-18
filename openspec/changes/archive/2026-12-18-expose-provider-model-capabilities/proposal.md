# Proposal

## Why

Applications can list advisory Anthropic and OpenAI model IDs but cannot inspect the per-endpoint metadata the pinned TypeScript SDK publishes. Expose those catalog results for [#1135](https://github.com/grafana/ai-sdk/issues/1135) without turning request-time family guesses into catalog facts.

## What Changes

- Add synchronous, credential-free lookups for Anthropic and OpenAI, keyed by the exact model ID. Return the provider, model ID, and all endpoints in the upstream public result.
- Expose typed operation capabilities and provider-option descriptions and support, preserving unsupported, unknown, conditional, and undeclared values.
- Generate the Go tables from the registered upstream public projections and check the complete result set in CI.
- Leave model construction, `ModelIDs()`, request encoding and validation, other providers, and Gateway discovery unchanged. The result describes the pinned upstream catalog, not live availability or feature coverage of Go adapters.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `model-capabilities`: Add the public catalog contract alongside the existing Anthropic request-time capability requirements.

## Impact

Additive API in `provider`, `providers/anthropic`, and `providers/openai`. The conformance toolchain and CI gain a credential-free catalog check; Go builds and consumers do not need Node.js or an upstream checkout.
