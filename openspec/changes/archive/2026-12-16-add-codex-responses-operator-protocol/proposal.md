## Why

Official OpenAI SDK conformance on the mounted Responses API does not exercise
stock Codex configuration, tool execution, stateless continuation, disk
effects, or interrupt behavior. #1049 needs a separate operator protocol that
can fail closed before client launch.

## What Changes

- Pin the stock Codex release and document the route, model, tools and limits
  on the current Gateway and the separate #1241 product proposal.
- Add offline-only setup and proof checks for one harmless read/edit sequence
  and a separate interruption control. Report blocked, not executed, until an
  approved stock-client tool restriction and confinement path is proven.

## Capabilities

### New Capabilities

- `gateway-codex-operator-protocol`: Defines evidence and safety for an
  operator-local, scripted Responses workflow.

### Modified Capabilities

None.

## Impact

Only operator/test tooling and documentation. No production route changes,
binary or credential handling, third-party patches, required CI client row,
synthetic recorded fixture, or compatibility claim. Part of #1049.
