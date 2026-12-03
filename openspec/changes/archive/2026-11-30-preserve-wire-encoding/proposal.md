## Why

Fixed JSON fields should not require a second encoding through object maps. In OpenAI-compatible Chat requests, the current prompt metadata path also rounds opaque numbers through `float64` before sending them.

## What Changes

- Encode fixed UI and provider-domain fields directly, retaining field presence, discriminators and opaque payloads.
- Keep maps at provider extension boundaries. Preserve OpenAI-compatible prompt extension values without numeric coercion and keep existing extension precedence in Chat and Converse requests.
- Leave readers, legacy compatibility, SSE, and the strict ProviderWire HTTP codec unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openai-compatible-request-transform`: Specify prompt extension fidelity and collision precedence before the optional request transform.
- `provider-v4-core-types`: Validate emitted stream timestamps and source metadata, not discarded values.

## Impact

UI history persistence, the provider-domain JSON writers, and the OpenAI-compatible and Bedrock request builders. No public API changes.
