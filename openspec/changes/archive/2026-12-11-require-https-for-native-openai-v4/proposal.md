# Proposal

## Why

OpenAI Go v4 rejects authenticated plaintext HTTP, but Gateway currently allows HTTP endpoints for native OpenAI in some configurations. Adopt the transport protection explicitly so users get a configuration error before inference rather than a runtime SDK refusal.

## What Changes

- **BREAKING:** Require HTTPS for Gateway `type: openai` at operator startup, stack-catalog admission and use, and BYOK decoding. A listed HTTP URL no longer qualifies for native OpenAI, including on loopback. Preserve the existing HTTP rules for other provider types.
- **BREAKING:** Move the native OpenAI and Bedrock Mantle Go integration surfaces to `openai-go/v4` at v4.3.0. Callers supplying SDK clients, raw request options, or SDK-typed Mantle configuration must use v4 types. The simple constructor and `provider.LanguageModel` contract remain unchanged.
- Preserve Gateway's explicit credentials, shared hardened model client, provider wire behavior, pinned Vercel conformance, and Mantle authentication and routing. Move deterministic native OpenAI proof paths to trusted TLS; do not bypass the SDK transport guard.
- Defer the v1-to-v2 change for the Agent Observability test adapter. Keep its v1 SDK oracle and the native Anthropic provider's existing v2 dependency separate.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openai-responses-provider`: Use v4 client and raw option types and keep SDK credential transport enforcement.
- `bedrock-mantle-responses-provider`: Use v4 SDK types at the Mantle constructor without changing Mantle behavior.
- `gateway-provider-configuration`: Reject a non-HTTPS native OpenAI endpoint at operator startup.
- `gateway-custom-endpoints`: Require HTTPS in addition to an allowlist match for native OpenAI, including saved catalogs; preserve applicable HTTP endpoints for other providers.
- `gateway-request-byok`: Refuse a non-HTTPS OpenAI endpoint in any supplied account before provider I/O.

## Impact

The affected areas are the OpenAI and Bedrock modules, Gateway native model construction and endpoint validation, and their Go, replay, and cross-language test harnesses. Operators with a native OpenAI HTTP upstream must migrate it to a trusted HTTPS endpoint before deployment. Consumers of the affected Go SDK types must migrate imports together. No public Gateway request or response shape, SDK parity pin, first-party dependency policy, or release metadata changes.
