# Proposal

## Why

A clean transport close without a provider completion signal can leave usable output. SDK clients need to distinguish this interruption from a completed response and from a transport error, while native Gateway routes must still report an upstream failure.

## What Changes

- OpenAI Responses, including Bedrock Mantle Responses, and Bedrock Converse emit `interrupted` on a clean close without a completion or error signal.
- Partial output is preserved without promoting unfinished tool input to a tool call. Existing interrupted-step handling prevents local tool execution and follow-up steps.
- Explicit completions, provider errors, and malformed Bedrock frames keep their distinct outcomes.
- Native Gateway Chat Completions, Messages, and Responses report a cutoff as an upstream failure, not a successful finish or an internal lifecycle error. Invalid finishes and inspection denials keep their existing errors. Messages can still project a healthy later segment if the interrupted segment left no open blocks.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Define finish behavior for Responses streams that end without a terminal event.
- `bedrock-provider`: Report a clean frame-boundary EOF before `messageStop` as interrupted, not a retryable decode error.
- `gateway-execution-runtime`: Accept otherwise valid interrupted finishes for ProviderWire and the native adapters.
- `gateway-openai-chat-completions-adapter`: Preserve the upstream failure without sending `[DONE]`.
- `gateway-anthropic-messages-adapter`: Preserve the upstream failure on cutoff and allow a healthy later segment after a closed-block interruption.
- `gateway-openai-responses-codec`: Preserve the upstream failure envelope on interruption without emitting a completion or incomplete event.

## Impact

The provider stream adapters and downstream outcomes change. Both mounted Responses routes share the same codec. ProviderWire already represents interrupted finishes. No new API or dependency is required.
