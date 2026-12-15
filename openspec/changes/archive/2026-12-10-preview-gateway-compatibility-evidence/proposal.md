## Why

Gateway conformance reports contain execution evidence, but a report can describe a filtered run, a startup failure, or a different candidate. Reviewers need a local way to inspect one attempt without turning raw diagnostics or a passing row into a support claim.

## What Changes

- Add an opt-in offline projection of existing recorded inbound or standalone ProviderWire evidence, with versioned JSON and a Markdown preview.
- Confirm candidate, inventory, SDK pins and row references where the supplied evidence permits. Expose gaps instead of inferring support.

## Capabilities

### Modified Capabilities

- `conformance-testing`: preview the evidence of one Gateway conformance attempt.

## Impact

Conformance tooling, tests and contributor documentation only. No changes to required checks, provider behavior, agent execution, image publication, or public compatibility reporting.
