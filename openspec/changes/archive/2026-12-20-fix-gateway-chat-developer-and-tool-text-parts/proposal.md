## Why

#1331: a `developer` message in Chat Completions history returns 400, although native Chat Completions and the official SDKs use it as the instruction role. #1332: a `tool` message whose content is an array of text parts returns 400, although native accepts both forms.

## What Changes

- Accept `developer` messages and map them to provider system messages. They follow the same ordering rule as `system`: only before the first non-system message.
- Accept an array of text parts as `tool` message content, joined in order into the tool result text. Non-text parts stay refused.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-openai-chat-completions-adapter`: the request subset gains the `developer` role and tool text-part arrays.

## Impact

- `ai-gateway/openai/chatcompletions/request.go` and tests. No route, manifest or provider change.
- A backend with no separate developer role sees the same system message it sees for `system`.
- Not covered: the request-only probes `history.developer` and the tool text-block probe from #1289 are not in the repo yet.
