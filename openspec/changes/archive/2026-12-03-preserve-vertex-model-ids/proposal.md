## Why

Vertex serves some model IDs without a version suffix. The Anthropic provider appends `@latest` to every ID outside its curated aliases, so Go callers cannot invoke an unfamiliar bare Vertex ID as supplied.

## What Changes

- Preserve Vertex model IDs outside the curated alias map, including bare IDs and IDs with an explicit version suffix.
- Keep the known alias mappings and direct Anthropic requests unchanged.
- **BREAKING**: Callers of either Vertex constructor or the public resolver that relied on implicit `@latest` must include `@latest` explicitly to keep the previous model target.

## Capabilities

### Modified Capabilities

- `anthropic-model-ids`: Resolve unknown Vertex IDs literally and preserve explicit versions.

## Impact

The `providers/anthropic` module changes the result of `ResolveVertexModelID` and the model sent by both Vertex constructors. Signatures, authentication, model lists, and transport framing do not change.
