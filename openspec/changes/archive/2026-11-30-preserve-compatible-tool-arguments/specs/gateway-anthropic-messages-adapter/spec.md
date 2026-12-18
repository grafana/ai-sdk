## ADDED Requirements

### Requirement: Unary Messages tool use represents no arguments as an object

For a unary result with a tool-call finish, the Messages adapter SHALL emit a present blank provider argument string as an empty `tool_use.input` object. It SHALL preserve valid objects and SHALL NOT replace absent or malformed input, or blank input in a partial result.

#### Scenario: Completed no-argument tool use

- **WHEN** a unary provider result finishes with a tool call whose arguments are present and blank
- **THEN** the Messages client receives a `tool_use` block with `input: {}`

#### Scenario: Unusable or incomplete input

- **WHEN** unary tool input is absent, malformed, or blank on a partial result
- **THEN** the adapter returns its fixed upstream error rather than creating an input object
