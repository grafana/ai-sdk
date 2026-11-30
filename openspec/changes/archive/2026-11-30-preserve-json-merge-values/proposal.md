## Why

A UI message metadata update can round an unrelated number or reject valid JSON with a large exponent. UI assembly and provider option merging also implement the same nested-object rules separately.

## What Changes

- Use one nested JSON-object merge rule while retaining the boundary-specific handling of absent inputs and provider option types.
- Preserve numeric tokens in assembled Go message metadata and document how Go handles top-level non-object updates.
- Exercise pinned object-merge cases, public reader and step behavior, and deterministic Go/TypeScript UI assembly.

## Capabilities

### Modified Capabilities
- `ui-message-stream-reader`: Specify metadata merge and lossless numeric behavior.
- `stream-text-lifecycle`: Specify the JSON values passed through step-provider option merging.

## Impact

Improves the root SDK's metadata fidelity without changing chunk serialization, public types, provider namespace representation, or provider fixture inputs.
