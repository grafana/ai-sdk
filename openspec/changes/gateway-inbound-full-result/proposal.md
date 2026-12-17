## Why

Mounted inbound replay can pass while the Gateway drops SDK-visible fields or changes stream events. The acquisition projection remains useful for checking faithful replay, but it is not the full client contract.

## What Changes

- Compare full results and ordered events from the pinned Chat Completions and Messages SDKs, mounting the Gateway on one path and replaying the same genuine bytes directly on the other.
- Validate captured Gateway Chat Completions responses against pinned published OpenAPI schemas, independently of SDK parsing.
- Retain existing acquisition projection, native request and incremental delivery checks.

## Capabilities

### Modified Capabilities

- `conformance-testing`: Full matching-dialect SDK comparison and published Chat Completions response validation.

## Impact

Changes the existing offline Gateway conformance lane only. No new acquisitions, CI jobs or Gateway product behavior. Messages schema validation and the Responses lane are outside this change.
