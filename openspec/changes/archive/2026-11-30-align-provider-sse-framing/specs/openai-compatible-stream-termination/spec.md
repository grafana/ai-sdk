## ADDED Requirements

### Requirement: Only complete SSE events supply a finish reason

The Compatible provider SHALL consume UTF-8 SSE data events delimited by an empty line. It SHALL accept LF, CR and CRLF line endings, join consecutive or interleaved data fields with LF and discard pending incomplete event data at EOF. Existing finish and error handling SHALL act only on dispatched data. A CR-delimited empty line dispatches even if its CR is the last byte, unlike the pinned TypeScript reader which defers that CR until another read.

#### Scenario: Final finish frame missing an empty line

- **WHEN** a stream delivers complete text events followed by an incomplete event with a finish reason and usage
- **THEN** the incomplete event SHALL contribute neither a finish reason nor usage
- **AND** the existing missing-finish error SHALL be emitted if no previous event supplied a finish reason or error outcome
