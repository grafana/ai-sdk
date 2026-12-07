## ADDED Requirements

### Requirement: Streamed tool calls serialize a string input

A provider stream part with type `tool-call` SHALL serialize its `input` as a JSON string, including when the input is empty.

#### Scenario: Empty tool-call input

- **WHEN** a streamed tool call carries an empty input string
- **THEN** the serialized part SHALL include `"input": ""`
- **AND** unrelated stream part types SHALL NOT gain an input field as a result of this rule
