# Design

## Context

See proposal.md for the user impact. The provider already resolves portable effort, merges explicit configuration, and nests reasoning for non-GPT-OSS OpenAI. Reference: registered `@ai-sdk/amazon-bedrock@5.0.155`, Vercel `768cd3ac4d4940cfe989a32d48dd3701d2ab835e`, `amazon-bedrock-model-catalog.ts` and `amazon-bedrock-chat-language-model.ts` plus their tests. This is provider-implementation coverage, currently mixed in PARITY.md.

## Goals / Non-Goals

Reuse the established request conversion and precedence; do not expose a public model-family enum or capability API. Existing provider recordings remain unchanged.

## Decisions

- Recognize `amazon.ergo-1.0` by substring, matching the registered upstream fallback for profile ARNs. An exact-only catalog would miss profiles; stronger validation would diverge.
- Reuse nested OpenAI effort projection but preserve Ergo's low-through-max effort domain. None/minimal use the existing compatibility warning convention; xhigh must not clamp to high.
- Keep explicit effort and disabled-config precedence, raw sibling fields and caller-owned maps unchanged.
- Include the two catalog IDs in ModelIDs because the list is advisory and already represents upstream catalog choices. No image/function capability enforcement is added.
- Use synthetic HTTP requests and focused conversion tests for request evidence; no corresponding recorded Ergo fixture exists. This does not claim live API acceptance. No new deviation is introduced.

## Risks / Trade-offs

- Shared reasoning code could alter Nova/OpenAI → retain existing suite and add negative controls.
- The substring rule accepts unlisted IDs containing the marker → deliberate parity with the pinned upstream, without claiming AWS availability.
- Upstream source has precedence for Anthropic/OpenAI when markers overlap → preserve existing family routing.

## Migration Plan

No migration; ordinary Bedrock module release. Revert the patch to restore previous behavior.
