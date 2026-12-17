## ADDED Requirements

### Requirement: Messages output is limited to declared client functions

The adapter SHALL emit `tool_use` only for a client-executed function declared in the current Messages request. It SHALL check the exact tool name and the provider execution marker before emitting a block. Streamed tool input SHALL use JSON encoding (explicit or default). The adapter SHALL NOT expose provider-native tool work as client functions.

#### Scenario: Unsupported tool output
- **WHEN** a provider starts tool input or returns a tool call that is provider-executed, does not match a declared function, or streams non-JSON input
- **THEN** the adapter fails with its fixed upstream error before opening the unsupported tool block, and a stream emits no `message_stop`
