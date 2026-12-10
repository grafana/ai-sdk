## Why

An inference call cannot rely on its host having a request deadline. Without one, an active stream or silent unary body can hold resources indefinitely, and the native Anthropic SDK can reject large unary requests before sending them. A caller should also receive SSE headers as soon as the Gateway accepts the stream.

## What Changes

- Give all production inference operations one configurable absolute execution budget, default `4m30s`, while retaining earlier caller and host deadlines.
- Use existing protocol timeout errors, stop attempts when the budget expires, and report budget expiry separately from cancellation.
- Flush Chat Completions and Messages headers after successful stream setup without emitting a new SSE event.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-resource-policy`: inference budget and documented limit ownership.
- `gateway-execution-runtime`: accepts the budget separately from idle and drain limits.
- `gateway-plugin-host`: inherited deadlines and Gateway-owned execution budget.
- `providerwire-v4-unary-runtime`: one effective execution deadline.
- `providerwire-v4-streaming-runtime`: shared deadline, idle and drain responsibilities.
- `gateway-openai-chat-completions-adapter`: early header flush; adapters do not own the budget.
- `gateway-anthropic-messages-adapter`: early header flush and shared limit ownership.

## Impact

Gateway plugin settings, shared inference runtime, native protocol adapters, and operator documentation. No provider implementation, manifest, platform policy, or event schema change.
