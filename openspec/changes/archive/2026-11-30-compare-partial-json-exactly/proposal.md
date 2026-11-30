## Why

The Go partial-output stream can drop distinct large integers because its comparison key uses binary floating-point numbers.

## What Changes

Preserve JSON number spellings in the deduplication key without changing the published bytes or the parser. Numeric aliases can trigger extra previews.

## Capabilities

### Modified Capabilities

- `structured-output`: define partial snapshot comparison.

## Impact

Publication may flush buffered text sooner. Assembled text, final parsing and array element progress are unchanged.
