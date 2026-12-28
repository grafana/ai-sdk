## Decision

The pinned `@ai-sdk/anthropic` 4.0.120 defaults tool streaming on for streams. Its tool preparation gives a per-tool boolean precedence and emits the field only when true. Use that override on each Anthropic Messages attempt. An explicit false wins over the legacy beta. Interpret the exact beta token locally without forwarding request headers. Unary calls and other targets need no override.

Chat Completions and Responses translate OpenAI tools without a native Anthropic streaming preference. Keep the provider default on both routes. ProviderWire already exposes the SDK options directly.
