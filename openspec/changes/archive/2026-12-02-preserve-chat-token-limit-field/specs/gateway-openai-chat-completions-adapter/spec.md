## ADDED Requirements

### Requirement: Choose the native token-limit field per compatible provider

Each OpenAI-compatible candidate SHALL send the effective Chat output limit
as `max_tokens` by default or as `max_completion_tokens` when its provider
configuration enables `useMaxCompletionTokens`. Both accepted Chat input
fields SHALL produce the same behavior.

#### Scenario: Compatible fallback uses a different field

- **WHEN** a Chat call with an output limit falls back from a provider with
  `useMaxCompletionTokens` enabled to a provider using the default
- **THEN** the primary request sends only `max_completion_tokens` and the
  fallback sends only `max_tokens`, with the same limit
- **AND** this applies to unary and streaming requests
