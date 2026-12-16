## MODIFIED Requirements

### Requirement: Official client comparison over recordings

Each in-scope recorded OpenAI input SHALL be replayed to `openai-go` and to the `openai` Node SDK twice, once directly and once through the Go OpenAI provider and the codec. The two results SHALL match on output item types and order, message text, function call names and arguments, reasoning summaries and usage, excluding IDs and timestamps.

#### Scenario: Recorded inputs in scope

- **WHEN** the codec comparison runs
- **THEN** it SHALL cover `simple-text`, `tool-call`, `parallel-tool-calls`, `multi-tool-chain`, `reasoning-text`, `reasoning-tool-use` and the `structured-array-output`, `structured-choice-output`, `structured-json-output`, `structured-json-output-length` and `structured-json-raw-output` recordings
- **AND** it SHALL NOT add or change any recording

#### Scenario: Additional mounted comparison

- **WHEN** the authenticated namespace route is exercised by the recorded successful stream comparison defined by `conformance-testing`
- **THEN** the selection SHALL cover distinct supported stream and format families, including the property-name schema projection
- **AND** a completed recording with the same native schema and no output limit SHALL NOT be required as a separate mounted terminal or format case
