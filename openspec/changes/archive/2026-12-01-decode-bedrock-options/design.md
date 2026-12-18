## Context

The registered `@ai-sdk/amazon-bedrock@5.0.149` [Converse builder](https://github.com/vercel/ai/blob/0411a13df36b20bf6c67c82c1056e99d0e48257b/packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.ts#L736) consumes five specialized options before spreading the remaining properties. Its option schema validates metadata as a string record.

## Decisions

- Use the Go standard library's embedded fallback with ordinary `encoding/json` defaults. It captures unmatched names and raw values in the same decode as known fields; no name inventory or reconciliation pass.
- Read the budget as an optional integer. Keep the public integer field and distinguish a present zero from omission during request conversion.
- Forward supported `cachePoint` and `anthropicBeta` values through the existing typed writer, including empty beta lists. The pinned beta schema is a string array; cache-point controls use typed `type` and `ttl` fields. Unknown members within a known option are not top-level extensions.
- Continue validating raw metadata and replace its parse errors with a message that does not include contents.
- Leave typed encoding, namespace selection, and the final Converse request overlay unchanged.
