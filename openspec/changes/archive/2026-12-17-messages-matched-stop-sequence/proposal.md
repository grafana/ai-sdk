## Why

Messages preserves the `stop_sequence` reason but drops the matched literal, so clients disagree with the recorded Anthropic result.

## What Changes

Preserve the matched sequence in unary responses and the final SSE delta when the provider identifies it. Keep null when the value is absent or cannot be matched to the request.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Project the reported matching stop sequence.
