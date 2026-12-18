## Why

The Connect coding agent page already issues a key that can invoke catalog Responses, but Codex users must assemble configuration themselves. Add a copyable recipe and usage-tracking choices without changing credential scope or model routing. This is the Codex phase of the Connect coding agents goal and closes #1123.

## What Changes

- Enable Codex and let the user select one default model from the existing served-model list.
- Copy Codex TOML and the shared shell export separately. Support Gateway and agento11y CLI recording using the existing catalog policy.
- Recognize Codex's native session hint on catalog Responses for Gateway recording.

## Capabilities

### Modified Capabilities

- `gateway-connect-coding-agent`: Codex model selection, configuration, and launch.
- `gateway-customer-telemetry`: Bounded Codex agent and session attribution.

## Impact

Requires the Codex-compatible Responses adapter from #1241 at runtime. No changes to key management, model discovery endpoints, the Responses codec, or hosted-tool support.
