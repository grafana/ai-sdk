## ADDED Requirements

### Requirement: Unary synthetic JSON-tool text

In a unary Converse response, the provider SHALL surface the injected `json` tool's input as JSON text, not as a tool-call part. For responses accepted by the pinned adapter whose tool input contains Unicode scalar values and finite binary64 numbers, this text SHALL match the pinned adapter's stringification for separator escaping, object member order, duplicate members, and number formatting.

#### Scenario: Real and literal separator sequences

- **WHEN** the synthetic tool input contains U+2028 or U+2029 and literal backslash-u sequences in property names or string values
- **THEN** the text SHALL contain the real separators as characters and keep literal backslashes correctly escaped so parsing the text recovers both forms

#### Scenario: Ordered compact unary result

- **WHEN** the synthetic tool returns a JSON object with duplicate members, index-like keys, or numbers in exponent notation, and Converse reports `tool_use`
- **THEN** the text SHALL retain the last duplicate value in its property's original position, order index keys before other keys as JavaScript does, and render numbers as in the pinned adapter
- **AND** the unified finish reason SHALL be `stop` with raw reason `tool_use`
