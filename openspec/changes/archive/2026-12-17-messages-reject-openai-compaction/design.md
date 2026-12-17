## Decision

The pinned @ai-sdk/openai 4.0.134 emits a custom provider part with kind `openai.compaction` and encrypted continuation metadata. Messages has no representation for replaying it. Reuse the existing fixed stream error on that kind and do not report normal completion. Unary already refuses custom content. Chat Completions and Responses already refuse this stream kind; ProviderWire can still carry it.
