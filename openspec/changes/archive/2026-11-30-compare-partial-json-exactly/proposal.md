## Why

The partial-output stream delivers raw JSON but currently uses binary floating-point numbers to decide whether to publish it. Different values a Go consumer can read exactly may collapse to one snapshot.

## What Changes

- Compare numbers in parsed partial snapshots by exact decimal value.
- Retain semantic object and ordered array comparison, per-step deduplication, and unmodified snapshot bytes.
- Keep partial parsing, final parsing, and array element progress unchanged.

## Capabilities

### Modified Capabilities

- `structured-output`: define when two partial snapshots are equivalent.

## Impact

The Go partial-output stream can publish a meaningful change sooner and consequently flush buffered text sooner. The UI chunk schema and the assembled text of each part do not change.
