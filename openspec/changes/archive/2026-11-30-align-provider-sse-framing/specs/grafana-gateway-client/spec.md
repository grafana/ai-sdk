## ADDED Requirements

### Requirement: Incremental SSE data framing

The client SHALL consume UTF-8 SSE data events delimited by an empty line. It SHALL accept LF, CR and CRLF line endings, join data fields with LF and discard pending incomplete event data at EOF. Event names and transport fields SHALL NOT affect ProviderWire part decoding. A CR-delimited empty line dispatches even if its CR is the last byte, unlike the pinned TypeScript reader which defers that CR until another read.

#### Scenario: Complete and incomplete CR-delimited events

- **WHEN** the stream contains an event terminated by a CR-delimited empty line and then another event without an empty line
- **THEN** the parser SHALL dispatch the first event and discard the incomplete event
