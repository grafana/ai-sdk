## Context

Main 6b91ca73 lacks `structuredOutputText`. Reference: registered Vercel commit 768cd3ac4d4940cfe989a32d48dd3701d2ab835e, `ai@7.1.1`, `@ai-sdk/openai@4.0.130`, `@ai-sdk/provider@4.0.40`, `@ai-sdk/gateway@4.0.163`. Reviewed Responses converter and tests (including empty and refusal cases), provider result type and both extraction middleware implementations.

## Goals / Non-Goals

Implement optional unary answer selection end to end. No stream changes and no change to the existing `generate-text-collects-stream` deviation. High-level Go GenerateText/Agent.Generate still parse collected stream text; upstream selection applies only to doGenerate. Existing full content remains the fallback for callers when selection is absent.

## Decisions

- Use `*string` with `omitempty`: nil means absent and an empty string is an explicit final answer. A plain string would lose that distinction.
- Carry the JSON request flag in OpenAI build metadata. Overwrite the selection on each final-answer message with all output text/refusal strings joined, including a message with no parts. Retain content, annotations, phase metadata, usage and history.
- Mantle delegates to OpenAI Responses and inherits selection; test the public Mantle call with a fake transport.
- Reuse the same ExtractReasoning transformation for content and selection; ExtractJSON calls its chosen transform for both. Other wrappers preserve the result.
- Add a string-only optional ProviderWire property. Validate UTF-8 at the server boundary and reject null/non-string fields in the Go client. The pinned Gateway TypeScript client spreads the unary response body.
- Extend conformance snapshots to compare optional selection. Replay the unchanged imported phase response with JSON request options and regenerate expectations from the pinned TypeScript provider. Focused synthetic tests cover multiple finals, empty, refusal, middleware and both clients; these are not live recordings.

## Risks / Trade-offs

- The imported phase fixture contains prose, not valid JSON: this proves selection and preservation, not parsing or provider acceptance of a JSON request. Focused synthetic cases prove JSON payload selection; no live provider acceptance is claimed.
- Core stream parsing still sees all text. Document that boundary instead of changing the stream protocol or silently filtering history.
- Old Go clients discard the optional new field. Deploy updated clients to consume it; baseline unary content is preserved.

## Migration Plan

Additive field, no configuration migration. Revert field producers/consumers together if rolled back.

## Open Questions

None for this unary packet. A separate change would be required to revise Go high-level generation architecture.
