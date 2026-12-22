## Why

A Messages stream could drop OpenAI compaction output and report a normal turn even though that output carries continuation state the client cannot replay.

## What Changes

Fail safely on unsupported custom stream output, including OpenAI compaction, and preserve existing behavior for Anthropic start and fallback markers. Do not change native compaction conversion or replay.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Reject unrepresentable OpenAI compaction output.
