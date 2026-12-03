## Why

Issue #1036: upstream-shaped custom Anthropic beta options are silently ignored because Go exposes `betas` instead of `anthropicBeta`.

## What Changes

Rename the exported Go field `AnthropicOptions.Betas` to `AnthropicBeta` and its JSON key to `anthropicBeta`. This is a breaking source change. Raw `betas` is ignored, matching upstream; no compatibility alias is introduced. Existing merging and deduplication stay in place.

## Capabilities

### New Capabilities

- `anthropic-beta-option`: canonical custom beta options on the shared Anthropic adapter.

### Modified Capabilities

- `anthropic-safeguards`, `anthropic-structured-output`, `anthropic-tool-options`, `mcp-server-tools`: update references to the renamed Go option without changing their behavior.

## Impact

Direct Anthropic, Vertex and Foundry requests, including options received through ProviderWire. Typed callers must rename the field; raw callers must use the upstream key. No dependency or upstream baseline upgrade.
