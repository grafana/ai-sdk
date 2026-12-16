## Why

The offline preview reconciles one Gateway run, but its caller-supplied CI IDs and local diagnostic links are not suitable for a report that can be shared. [#1050](https://github.com/grafana/ai-sdk/issues/1050) needs reproducible evidence with an explicit scope and provenance.

## What Changes

- Generate versioned Markdown and JSON from an explicit public Build & Test run attempt, with a machine-readable JSON Schema.
- Reuse the existing projector and verify the CI attempt, artifact digest, candidate checkout, rows, and fixture provenance before admitting a recorded inbound pass.
- Keep unselected, blocked, failed, unverified, refused, and contract-excluded behavior separate from confirmed support. Do not publish source diagnostics, introduce a CI job, or admit unaudited evidence.

## Capabilities

### Modified Capabilities

- `conformance-testing`: shareable, scoped reporting over actual CI evidence.

## Impact

Conformance tooling and documentation only. No fixture, runtime, upstream pin, or required CI policy changes. This is part of #1050, not agent or live evidence admission.
