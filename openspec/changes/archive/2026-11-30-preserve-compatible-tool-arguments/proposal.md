## Why

The OpenAI-compatible adapter rewrites tool arguments before they reach the caller. That loses provider evidence and applies an execution default at the wrong boundary.

## What Changes

- Preserve the argument string in direct unary results and completed streamed tool calls.
- Serialize the required string `input` on streamed provider tool calls even when empty.
- Keep execution defaulting and rejection of malformed inputs in core. Preserve the native Gateway Chat and unary Messages output conventions for successful no-argument calls.
- Do not change Chat request conversion, tool-call correlation, or public Go types.

## Capabilities

### New Capabilities

- `openai-compatible-tool-arguments`: preserve raw Chat tool argument strings at the provider boundary.

### Modified Capabilities

- `provider-v4-content-model`: require the serialized streamed tool-call input string, including when empty.
- `gateway-openai-chat-completions-adapter`: normalize completed no-argument calls only where needed for native Chat output.
- `gateway-anthropic-messages-adapter`: represent a completed unary no-argument call as an empty tool-use input object.

## Impact

OpenAI-compatible provider results, provider stream-part JSON, and focused offline Go/TypeScript replay.
