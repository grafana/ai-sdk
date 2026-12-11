# Proposal

## Why

Bedrock Converse currently ignores portable reasoning for Amazon Ergo 1.0 and forwards inference settings it rejects. Issue #1134 identifies the missing behavior in the registered `@ai-sdk/amazon-bedrock@5.0.155` baseline.

## What Changes

- Recognize Ergo IDs, including inference-profile ARNs containing `amazon.ergo-1.0`.
- Send effort under `additionalModelRequestFields.reasoning.effort`, preserving sibling fields and explicit option precedence.
- Strip temperature, topP and stop sequences with baseline warning text; use the same corrected text for OpenAI models.
- Add the two registered Ergo IDs to advisory `ModelIDs()`.

Non-goals: Mantle, live-provider recordings, new public capability APIs, changes to other model families.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `bedrock-provider`: Ergo Converse effort routing and rejected settings.

## Impact

Bedrock request conversion, model recognition/catalog, focused synthetic HTTP request tests and provider guide. No dependency or public interface changes.
