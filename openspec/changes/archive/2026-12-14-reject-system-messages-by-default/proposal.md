# Proposal

## Why

Conversation history can come from a UI client and must not gain system priority by default. The orchestration API should distinguish conversation messages from application-owned instructions, matching the registered upstream default.

## What Changes

- **BREAKING**: Reject system-role messages in conversation inputs and explicit per-step message overrides before model invocation unless `WithAllowSystemInMessages(true)` is set.
- Keep application-owned instructions, UI message conversion, provider calls, and native Gateway route semantics unchanged.
- Document how to migrate trusted instructions and when ordered system messages need an opt-in.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `functional-options`: Apply the shared conversation-role policy to streaming, generation, structured output, and Agent calls.

## Impact

The Go orchestration API changes its default; provider and Gateway APIs retain their request contracts. No dependency or stream schema changes are needed.
