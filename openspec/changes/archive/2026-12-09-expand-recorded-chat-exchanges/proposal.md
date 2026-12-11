## Why

A single text stream cannot verify the public Chat SDK behavior for unary
results, structured output, or tool histories.

## What Changes

- Record and replay distinct native Chat operations and bounded tool exchanges.
- Verify the SDK's actual returned IDs and arguments before sending a continuation.
- Preserve original provider inputs and keep the legacy Chat check required.

## Capabilities

### Modified Capabilities

- `conformance-testing`: recorded unary and multi-turn Chat evidence.

## Impact

Conformance tooling and offline fixtures only. No Gateway product behavior changes.
