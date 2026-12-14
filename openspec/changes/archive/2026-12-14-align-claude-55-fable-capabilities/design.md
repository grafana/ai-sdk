# Design

## Context

The registered reference is Vercel AI SDK `768cd3ac`, Anthropic 4.0.115 and Amazon Bedrock 5.0.155. The Messages adapter and Converse adapter already have the request routing these capability rows need, but not the right rows. The pinned Bedrock catalog permits native output on Opus 5.5, but not on Fable 5.1/5.2. It does not add the Anthropic Messages toolset to Converse.

## Goals / Non-Goals

- Reuse existing request and provider tool contracts. Keep older Claude behavior unchanged; leave inline system controls and unrelated capability corrections outside this change.
- Normalize the toolset protocol at the Anthropic adapter boundary without adding a tool executor or widening the provider interfaces.

## Decisions

- Add specific Anthropic capability rows ahead of broad family cases. Extend the existing Converse Claude 5 reasoning model matching and forced-choice routing instead of sharing model tables across public modules. Explicit Converse budget configuration is not rewritten by the pinned provider.
- Use the pinned Go client’s native toolset declaration and tool use/result wire fields. Validate returned members against the effective toolset after choice filtering and keep the member action authoritative. Reuse existing custom-tool names, tool-call IDs and Anthropic provider metadata on replay. Streams aggregate member input until it is validated, then emit the normal tool input and call events.
- Use existing `provider.Tool` ID and args rather than introducing a public factory. The local executor remains application-owned. Messages transports share this request projection, as in the pinned adapter; direct Anthropic is the toolset evidence boundary. This does not establish Vertex or Foundry availability.

## Risks / Trade-offs

- A provider toolset response can contain an unavailable member or malformed input. Reject it before emitting a tool call; provider stream errors use the existing error channel.
- No reusable recorded toolset input is available. Use pinned-source request/response evidence and focused fixture-free tests, plus cross-language checks for changed frontend behavior. Record the live-acceptance gap.
