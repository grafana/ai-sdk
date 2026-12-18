## Why

Chat Completions and Responses reject undeclared calls only after they may have exposed an actionable function start to a client.

## What Changes

Require a declared function at the start of streamed tool input, matching the existing check on completed calls. Keep existing argument and terminal handling.

## Capabilities

### Modified Capabilities

- `gateway-openai-chat-completions-adapter`: Fail before the initial undeclared tool delta.
- `gateway-openai-responses-codec`: Fail before the undeclared function item enters output.
