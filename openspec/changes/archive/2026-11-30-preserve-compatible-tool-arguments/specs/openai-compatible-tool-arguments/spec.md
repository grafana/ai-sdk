## ADDED Requirements

### Requirement: Direct Chat tool calls preserve raw arguments

The OpenAI-compatible provider SHALL pass a Chat tool argument string through unchanged in direct unary results and SHALL return the concatenated argument fragments unchanged in completed streamed tool calls. It SHALL NOT trim, parse, or substitute those strings.

#### Scenario: Direct unary or streamed call returns raw arguments

- **WHEN** a Chat tool call carries an empty string, whitespace only, valid JSON with surrounding whitespace, or malformed nonblank text
- **THEN** the direct provider result or completed stream part SHALL contain that exact string

#### Scenario: Core executes or rejects the completed call

- **WHEN** core prepares execution of a registered tool with blank arguments
- **THEN** it SHALL use an empty object for validation and execution
- **AND** malformed nonblank arguments SHALL be rejected before execution
