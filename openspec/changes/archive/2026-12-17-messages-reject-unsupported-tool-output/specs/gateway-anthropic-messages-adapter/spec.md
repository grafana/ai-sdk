## ADDED Requirements

### Requirement: Messages output is limited to declared client functions

Before opening a `tool_use` block, the adapter SHALL require the normalized tool name to match a function declared in the current Messages request, no provider-executed marker, and JSON or default encoding on a stream input start. The adapter SHALL check the name and ownership again on a final tool call without using opaque metadata to infer native tool type.

#### Scenario: Unsupported tool output
- **WHEN** a normalized tool input start or call fails these checks
- **THEN** the adapter fails with its fixed upstream error, opens no block for that part, and emits no `message_stop`
