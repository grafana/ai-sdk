## Why

The mounted OpenAI Responses comparison covers successful streams. A native terminal event, an SDK exception and the final status sent by the Gateway are different evidence. Treating them as interchangeable can hide an incorrect terminal, a misleading retry signal or exposed provider diagnostics.

## What Changes

- Add credential-free mounted failure and interruption tests through the pinned official OpenAI Go and Node clients.
- Replay the pinned upstream quota trace unchanged, and identify synthetic post-start failure, incomplete and interruption mechanics separately.
- Provide a mounted replay entry point for the `#1176` length-limited acquisition. Its caller must require the recorder's validated genuine fixture; this change does not claim that the fixture has landed.
- Keep existing success rows, route policy tests and provider recordings unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `conformance-testing`: Add evidence for Responses failure and termination boundaries on the mounted namespace endpoint.

## Impact

Changes the offline conformance harness and documentation. Does not change Gateway runtime behavior, route selection, provider settings, the recorded-success inventory, or claims for Codex, catalog routes, or unary requests.
