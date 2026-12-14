# Proposal

## Why

A clean transport close without a provider completion signal can leave usable output. Clients need to distinguish this interruption from a completed response and from a transport error.

## What Changes

- OpenAI Responses, including Bedrock Mantle Responses, and Bedrock Converse emit `interrupted` on a clean close without a completion or error signal.
- Partial output is preserved without promoting unfinished tool input to a tool call. Existing interrupted-step handling prevents local tool execution and follow-up steps.
- Explicit completions, provider errors, and malformed Bedrock frames keep their distinct outcomes.
- Native Gateway Chat Completions and Messages report a cutoff as an upstream failure, not a successful finish or an internal lifecycle error. Messages can still project a healthy later segment if the interrupted segment left no open blocks.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Define finish behavior for Responses streams that end without a terminal event.
- `bedrock-provider`: Report a clean frame-boundary EOF before `messageStop` as interrupted, not a retryable decode error.
- `gateway-execution-runtime`: Treat an otherwise valid interruption as a valid provider finish for both native adapters as well as ProviderWire.
- `gateway-openai-chat-completions-adapter` and `gateway-anthropic-messages-adapter`: Distinguish valid interruptions from invalid output without adding a new native finish representation.

## Impact

The provider stream adapters and downstream outcomes change. ProviderWire already represents interrupted finishes. No new API or dependency is required.
