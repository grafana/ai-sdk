## Decision

Use the normalized reasoning-token count rather than provider-specific raw metadata. The pinned @ai-sdk/anthropic 4.0.120 converts `output_tokens_details.thinking_tokens` to V4 `outputTokens.reasoning`; the Anthropic Go client v2.21.0 reads that nested field for unary and streaming usage. Keep cumulative updates: an absent count leaves the previous count unchanged; an explicit zero is reported.
