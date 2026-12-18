## ADDED Requirements

### Requirement: Responses withholds undeclared streamed tool calls

Before adding a streamed function item, the codec SHALL check that the normalized tool name matches a function declared in the current request. Existing provider-ownership, input-encoding and argument checks SHALL apply.

#### Scenario: Undeclared streamed tool input
- **WHEN** the provider starts streamed tool input for an undeclared name
- **THEN** the codec emits `response.failed` with the fixed upstream error, without exposing that function item in any event or the terminal output
