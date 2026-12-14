# Proposal

## Why

The native providers' SDK decoders reject individual lines above 32 MiB, but don't bound the total data in one event. OpenAI Responses can lose terminal usage and metadata when a completion repeats several generated images; Anthropic Messages also rejects events below the upstream limit. The startup buffer can reject even smaller valid events.

## What Changes

- Bound one event in OpenAI Responses (including Bedrock Mantle) at 512 Mi UTF-16 code units and in Anthropic Messages (including Vertex) at 64 Mi units, matching upstream's ASCII capacities.
- Report overflow once on the provider stream and close the response without decoding a partial event.
- Use the startup budget as a handoff threshold rather than an error, while retaining classification of provider errors inspected during preflight.
- **BREAKING:** Native response framing no longer consults vendor SDK decoder registrations. SDK clients still control requests, including authentication, transports, and retries.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `sdk-provider-transport-context`: Bound native SSE events separately from startup lookahead and retain response-body ownership in the adapters.
- `openai-responses-provider`: Use bounded native SSE framing instead of SDK-configurable framing, preserving response normalization and malformed-event recovery.

## Impact

The OpenAI and Anthropic modules share the root SSE reader. Mantle and Vertex inherit the change through their existing adapters. No configuration options, frontend chunk schemas, or recorded fixtures change.
