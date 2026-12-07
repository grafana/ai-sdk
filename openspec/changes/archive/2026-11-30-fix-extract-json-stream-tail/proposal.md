## Why

A fixed 12-byte streaming buffer can emit a closing JSON fence before the text block ends or split a UTF-8 character into lossy, separately serialized deltas.

## What Changes

- Buffer only a possible trailing fence and whitespace for each default-transformed text block.
- Emit confirmed content without splitting UTF-8 characters.
- Preserve block IDs and whole-block custom transforms. Opening-fence and unary behavior, wire schemas, and JSON parsing are unchanged.

## Capabilities

### New Capabilities

- `builtin-middleware-extract-json`: Specify the existing middleware's streaming suffix and text block contracts.

### Modified Capabilities

None.

## Impact

`middleware.ExtractJSON` and its deterministic Go and TypeScript replay tests. No public API or dependency changes.
