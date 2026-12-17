## ADDED Requirements

### Requirement: Messages rejects OpenAI compaction output

The adapter SHALL reject the `openai.compaction` custom provider part in a stream because it cannot represent its continuation state in Messages.

#### Scenario: Compaction arrives after visible text
- **WHEN** the selected provider streams OpenAI compaction output, even after representable content
- **THEN** the adapter ends with the fixed upstream error, without exposing the compaction metadata or emitting `message_delta` or `message_stop`
