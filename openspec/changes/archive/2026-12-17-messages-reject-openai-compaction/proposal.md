## Why

A Messages stream could drop OpenAI compaction output and report a normal turn even though that output carries continuation state the client cannot replay.

## What Changes

Fail safely on OpenAI compaction output, as the other compatibility adapters do. Do not change Anthropic metadata handling or native compaction conversion and replay.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Reject unrepresentable OpenAI compaction output.
