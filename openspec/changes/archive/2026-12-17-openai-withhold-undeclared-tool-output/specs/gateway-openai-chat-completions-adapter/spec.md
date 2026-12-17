## ADDED Requirements

### Requirement: Chat withholds undeclared streamed tool calls

Before emitting the first tool delta, the adapter SHALL check that the normalized tool name matches a function declared in the current request. Existing provider-ownership, input-encoding and argument checks SHALL apply.

#### Scenario: Undeclared streamed tool input
- **WHEN** the provider starts streamed tool input for an undeclared name
- **THEN** the adapter emits the fixed upstream error without exposing a tool delta for that call or a successful terminal sentinel
