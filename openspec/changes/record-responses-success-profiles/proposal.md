# Record successful OpenAI Responses references

## Why

The mounted Responses checks use existing provider tapes, not fresh exchanges driven by the official Responses SDK. Provide a separate acquisition and replay path that can establish that stronger reference when an operator is cleared to record.

## What Changes

- Add exact direct-only selectors for completed text, one sequential function call and result, and strict JSON Schema output.
- Verify the actual native request, byte-exact SSE and independent pinned SDK observations before publishing evidence, and reject stale or mismatched evidence offline.
- Document the bounded preflight and how a later mounted row can consume reviewed captures.

## Capabilities

### Modified Capabilities

- `conformance-testing`: Guarded official Responses acquisition and offline replay for completed cases.

## Impact

Conformance tooling and documentation only. No live capture, new mounted case, credential mechanism, product behavior, or support claim is included.
