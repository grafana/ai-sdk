# Spec Delta

## ADDED Requirements

### Requirement: Bound one SSE event

The OpenAI-compatible provider SHALL bound one SSE event at 64 × 1024 × 1024 UTF-16 code units, counting data values and LF separators between data lines but not their field syntax. Pending non-data lines SHALL share the budget with accumulated data. The provider SHALL NOT impose a cumulative stream-size or event-count limit or expose a limit setting.

#### Scenario: Events fit individually

- **WHEN** the SSE data of each event is at or below the limit, including multi-line events at the exact limit
- **THEN** the provider SHALL process the complete events normally, even when the sum of their sizes exceeds the limit

#### Scenario: One event or pending line exceeds the limit

- **WHEN** event data or a pending line exceeds the limit, with or without a closing delimiter
- **THEN** the provider SHALL reject it without buffering excess data, regardless of HTTP read boundaries
- **AND** it SHALL emit a terminal, non-retryable stream error with an identifiable size-limit cause and a finish reason of `error`, without delivering partial or subsequent events
