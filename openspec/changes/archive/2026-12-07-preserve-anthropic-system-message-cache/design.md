# Design

## Context

See proposal.md for motivation. Fresh main `0189b07a` pins Anthropic 4.0.111 at `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`. Upstream `convert-to-anthropic-prompt.ts` lines 345–363 place a textless message's cache marker on its last tool change; lines 389–396 gate default hoisting. The corresponding tests cover reference changes and placement. This is provider-implementation parity, proved by generated synthetic requests and HTTP capture tests; no frontend protocol changes occur.

## Goals / Non-Goals

Honor per-source-message cache markers without consuming the validator twice. Keep current tool-reference support, source grouping and initial-system rules. Do not implement inline definitions (#813), message controls or separate consecutive system envelopes (#216).

## Decisions

- Use `*bool` for `AnthropicOptions.MidConversationSystemMessages`, matching other optional boolean options and upstream absent/false/true semantics. Resolve through the existing typed/raw option decoder, rather than creating a second parsing path.
- Apply the placement guard in shared conversion for direct, Foundry and Vertex. The registered Vertex provider constructs the same `AnthropicLanguageModel`; its option is not gated to direct API features. Foundry likewise uses shared conversion. This does not claim live model support; callers opt in for compatible models.
- Add the marker only on the final reference change of each source system message when no text is emitted. Use the existing validator to retain TTL validation and breakpoint accounting. Vertex's ignored changes do not consume a cache breakpoint.
- Keep the first block top-level regardless of the option. Default late-system hoisting remains unchanged.
- Extend the synthetic prompt harness to accept call-level provider options. Generate expected requests from the pinned npm package; retain synthetic provenance and do not modify recorded provider inputs.

## Risks / Trade-offs

- Models can reject mid-conversation system messages → retain opt-in and document model support.
- Inline definitions eventually need own-cache-control precedence → leave #813 explicit and avoid adding a partial inline-definition API.
- Adjacent systems still share an envelope → keep the existing #216 gap, while markers remain per source message.

## Migration Plan

Additive field with unchanged nil/false defaults. Rollback consists of reverting the change. No dependencies or baseline versions change.
