# Proposal

## Why

Providers can send keep-alives while a model is working. Applications need to observe opted-in keep-alives without mistaking them for model output or adding a new frontend event type.

## What Changes

- Add a payload-free provider stream part and expose it through `StreamText`.
- Allow Anthropic streaming callers to opt in to typed pings independently of raw chunk capture.
- Ignore typed pings at the Gateway boundary and omit them from the default UI projection.

## Capabilities

### Modified Capabilities

- `provider-v4-core-types`: Define the ping stream part.
- `anthropic-stream-finish-lifecycle`: Define opt-in ping emission and raw ordering.
- `stream-text-lifecycle`: Forward pings without counting them as output.
- `timeout`: Clarify the chunk deadline's semantic output requirements.
- `gateway-execution-runtime`: Consume typed pings without exposing them to inbound protocol adapters.

## Impact

The additions affect the provider and orchestration Go APIs and stream processing. Unary and public wire formats are unchanged.
