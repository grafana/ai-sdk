## Context

Pinned `@ai-sdk/openai-compatible` 3.0.105 emits `response-metadata` from the first chunk with identity, even if it has no text or tool delta. The Go provider does the same. The Gateway is a Go extension: it needs to represent that state as the public opening Chat chunk.

## Decision

Flush the assistant-role chunk when native identity becomes available. Use the existing fallbacks for absent fields and the existing late-metadata extension after the opening chunk. A metadata part with no identity does not by itself open the stream. Providers that supply no early identity still open at the first represented output or valid finish.

## Verification

Hold the rest of a provider stream until an official SDK has consumed the role chunk. Then release the stream and check the final text, finish, and stable public identity.
