## Why

The conformance harness can compare distinct provider requests as equal. A Go decoder accepts the first JSON value without checking for trailing bytes, and recursive request normalization changes tool outputs and application arrays before comparison.

## What changes

- Require exactly one JSON value in nonempty provider bodies and request snapshot lines.
- Preserve wire value types and content in captured snapshots. Allow only named provider request comparison exceptions.
- Add shared synthetic vectors and refresh affected request expectations from the pinned TypeScript replay without changing provider inputs.

## Capabilities

### Modified capabilities

- `conformance-testing`: Define request comparison boundaries and their regression coverage.

## Impact

Test-only Go replay, TypeScript tools, and affected request expectations. No provider runtime, baseline, recorded/imported input, or frontend changes.
