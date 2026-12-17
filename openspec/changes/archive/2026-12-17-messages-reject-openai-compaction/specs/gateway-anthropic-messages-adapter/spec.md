## ADDED Requirements

### Requirement: Messages rejects unsupported custom stream output

The adapter SHALL skip the normalized `anthropic.message_start` and `anthropic.fallback` parts in a stream. It SHALL reject other custom parts, including `openai.compaction`, whose continuation state it cannot represent.

#### Scenario: Unsupported custom output arrives after visible text
- **WHEN** the selected provider streams a custom part other than the two supported exceptions, even after representable content
- **THEN** the adapter ends with the fixed upstream error, without exposing the custom metadata or emitting `message_delta` or `message_stop`
