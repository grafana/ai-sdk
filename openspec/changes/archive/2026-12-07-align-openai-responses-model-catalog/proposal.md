## Why

Native OpenAI Responses still infers capabilities from model families, whereas the registered OpenAI 4.0.125 catalog declares per-model capabilities. This sends unsupported sampling and effort values, drops supported configuration updates and priority tiers, and advertises Chat-only models (#974).

## What Changes

- Resolve listed model capabilities explicitly, then dated snapshots, then the upstream generic reasoning/non-reasoning fallback.
- Separate prompt cache retention support from configuration updates.
- Align advisory Responses IDs and exact request warnings; preserve Mantle endpoint behavior.
- Add executable pinned-catalog evidence and focused serialized request regressions.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openai-responses-provider`: Per-model catalog lookup, effort resolution, sampling, retention, configuration updates, and advisory IDs.

## Impact

Internal native OpenAI request conversion and advisory IDs change; constructors continue accepting arbitrary IDs. No public type, dependency, upstream baseline, SSE, or Mantle capability changes. This fixes provider implementation parity; focused request tests supplement existing conformance snapshots without inventing recorded provider events.
