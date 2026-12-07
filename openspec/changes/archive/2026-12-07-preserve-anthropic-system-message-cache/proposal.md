# Proposal

## Why

Anthropic system messages containing only tool changes lose their cache breakpoint. Callers also cannot opt to retain a late system message in conversation order when no earlier system message exists. Both behaviors are available in the registered Anthropic 4.0.111 baseline and tracked by #1037.

## What Changes

- Apply a textless system message's cache control to its last supported tool-reference change, once per source message.
- Add the optional `AnthropicOptions.MidConversationSystemMessages` field with JSON key `midConversationSystemMessages`; true retains late system messages and the existing system beta, while nil/false preserves default placement.
- Verify unary/stream requests and generated pinned-upstream synthetic request snapshots.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `anthropic-prompt-conversion`: system placement and cache control on reference-only tool changes.

## Impact

Shared Anthropic request conversion and typed provider options, including the shared Vertex and Foundry placement path. Vertex continues to ignore unsupported tool changes. No dependency or baseline update. Inline tool definitions and their own-cache-control rule remain #813; system clearAt/effort and source-message boundaries remain #216.
