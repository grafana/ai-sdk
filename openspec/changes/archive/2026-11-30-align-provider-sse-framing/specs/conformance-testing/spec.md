## ADDED Requirements

### Requirement: SSE captures preserve complete provider data events

The recorder SHALL interpret UTF-8 SSE data fields by event, not by line. It SHALL skip only the exact `[DONE]` data sentinel and serialize each complete representable JSON object event as one fixture line while preserving JSON tokens. The recorder SHALL reject incomplete or unrepresentable captures before replacing the fixture set.

#### Scenario: Multiline data and invalid recording

- **WHEN** an event distributes one JSON object across multiple data fields
- **THEN** the recorder SHALL produce one fixture line
- **AND** if any event cannot be represented, it SHALL identify the failed capture and leave the existing fixture set unchanged

#### Scenario: Ambiguous or truncated capture

- **WHEN** a capture has incomplete trailing data, invalid UTF-8, ambiguous initial BOM handling, or an event dispatched only by a final CR that the pinned SDK did not consume
- **THEN** the recorder SHALL report the failing capture and leave the existing fixture set unchanged

#### Scenario: Event not representable on replay

- **WHEN** an event would exceed the Go replay fixture line size, produce an invalid replay event name, or change the event name on Anthropic replay
- **THEN** the recorder SHALL reject the capture before replacing fixtures
