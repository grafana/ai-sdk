## ADDED Requirements

### Requirement: Messages preserves thinking-token usage

Unary usage and cumulative stream usage SHALL report normalized reasoning tokens as `output_tokens_details.thinking_tokens` when provided, including an explicit zero. The adapter SHALL NOT estimate missing counts or add the thinking count to the reported output total.

#### Scenario: Thinking count becomes available
- **WHEN** the provider supplies a reasoning-token count in a unary result or stream usage update
- **THEN** the adapter reports that count as thinking tokens, without changing the semantics of `output_tokens`
- **AND** a later usage update that omits the count SHALL NOT erase a reported count
