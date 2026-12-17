## Decision

The pinned @ai-sdk/openai 4.0.134 emits a custom provider part with kind `openai.compaction` and encrypted continuation metadata. Messages has no representation for replaying it. Use an allowlist like Chat Completions and Responses, retaining Messages' existing exceptions for Anthropic start and fallback markers. Other custom parts use the fixed stream error; unary already refuses custom content. ProviderWire can still carry the original parts.
