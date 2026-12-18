## Why

Messages clients see total output usage but lose the provider's reported thinking-token count.

## What Changes

Project the normalized reasoning count into the Anthropic usage breakdown in unary and streamed messages. Do not infer a count or change total usage.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Preserve reported thinking-token usage.
