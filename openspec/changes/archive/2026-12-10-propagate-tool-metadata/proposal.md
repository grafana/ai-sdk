## Why

Application tools cannot identify their source in Go tool events or UI messages, unlike the registered ai 7.1.1 and provider-utils 5.0.88 baseline. Issue #905 tracks this missing core behavior.

## What Changes

- Expose application tool metadata and carry it through calls, results, errors, content and UI chunks.
- Keep metadata out of provider tool definitions and model conversation messages.
- Preserve the existing input-chunk provider-metadata fallback when application metadata is absent.
- Cover local, dynamic, invalid-input, preliminary and provider-executed paths with deterministic tests and frontend assembly.

## Capabilities

### New Capabilities

- `tool-metadata`: Application tool attribution across orchestration and UI boundaries.

### Modified Capabilities

None.

## Impact

Tool and typed-tool API, core stream/result types, UI translation, frontend integration tests and parity metadata. No dependency or provider contract changes.
