## Why

A streaming Claude Code request with a plain Read tool acquires `eager_input_streaming: true` on the way to Anthropic (#1335). That changes when the client receives partial tool arguments.

## What Changes

Honor per-tool opt-ins and the fine-grained tool streaming beta on streaming Messages requests to Anthropic. Keep the underlying SDK default and the other inbound protocols unchanged.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Preserve the caller's choice of tool input streaming.
