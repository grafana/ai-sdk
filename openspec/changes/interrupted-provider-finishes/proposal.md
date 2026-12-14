# Proposal

## Why

A clean transport close without a provider completion signal can leave usable output. Clients need to distinguish this interruption from a completed response and from a transport error.

## What Changes

- OpenAI Responses, including Bedrock Mantle Responses, and Bedrock Converse emit `interrupted` on a clean close without a completion or error signal.
- Partial output is preserved without promoting unfinished tool input to a tool call. Existing interrupted-step handling prevents local tool execution and follow-up steps.
- Explicit completions, provider errors, and malformed Bedrock frames keep their distinct outcomes.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Define finish behavior for Responses streams that end without a terminal event.
- `bedrock-provider`: Report a clean frame-boundary EOF before `messageStop` as interrupted, not a retryable decode error.

## Impact

The provider stream adapters and their downstream finish reasons change. No new API, Gateway adapter change, or dependency is required.
