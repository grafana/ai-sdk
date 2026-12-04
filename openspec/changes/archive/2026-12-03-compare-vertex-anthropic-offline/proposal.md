## Why

Direct Anthropic fixture replays and Go-only transport tests do not compare the actual Claude on Vertex route with upstream. Detect route and output regressions without external credentials or inference calls.

## What Changes

- Register the pinned Google Vertex package and require a unary and streaming differential through both public Vertex Anthropic constructors.
- Replay existing Anthropic Messages input without claiming a Vertex recording. Verify complete requests and provider results, with negative controls for routing and stream loss.

## Capabilities

### Modified Capabilities

- `conformance-testing`: add required offline managed-route evidence for Claude on Vertex AI.

## Impact

Conformance tests, lockfile, and baseline tooling only. No runtime changes, Gateway routing, or live Vertex acceptance.
