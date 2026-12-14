# Spec Delta

## MODIFIED Requirements

### Requirement: OpenAI stream response envelope lifecycle

`response.created` SHALL emit stream start and response metadata. `response.completed`, `response.incomplete` and `response.failed` SHALL supply mapped finish reason and usage. After a handed-off stream emits an error part, EOF alone SHALL NOT change its finish to `interrupted`. A clean EOF without a terminal response or stream error SHALL emit one finish with unified reason `interrupted` and no raw reason.

#### Scenario: OpenAI stream response envelope lifecycle

- **WHEN** a stream emits response.created, content events and then response.incomplete with usage
- **THEN** start and response metadata SHALL precede content, followed by finish with that usage and finish reason

#### Scenario: Clean EOF with partial output

- **WHEN** a Responses stream, including Mantle Responses, ends cleanly before a terminal response or error
- **THEN** the final finish SHALL be `interrupted`, with no raw reason and with finish metadata accumulated so far
- **AND** prior text, reasoning, tool input and complete tool calls SHALL remain visible without any synthetic block ends or unfinished tool calls

#### Scenario: Stream error then close

- **WHEN** a handed-off stream emits an `error` event and ends without a terminal response
- **THEN** it SHALL emit an error part and one final finish with unified reason `error`
