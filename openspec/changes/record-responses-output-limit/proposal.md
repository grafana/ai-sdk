## Why

The current native Responses recordings all finish successfully. An output
budget in a request or a fixture name cannot establish the Responses client's
behavior for a genuinely incomplete model response.

## What Changes

- Add one opt-in OpenAI Responses acquisition and independent offline replay
  for a model response that reaches its output budget.
- Preserve byte-exact native SSE, a redacted request, an official SDK
  observation, and provenance. Audit these separately from mounted evidence.

## Capabilities

- Modify `conformance-testing` to define direct Responses acquisition and replay.

## Impact

Conformance tools and evidence only. No product codec, mounted route, required
SDK matrix, or provider recording policy change.
