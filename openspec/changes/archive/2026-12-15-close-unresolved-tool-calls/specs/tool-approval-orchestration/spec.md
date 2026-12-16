## ADDED Requirements

### Requirement: Unresolved tool calls can be closed before continuation

The SDK SHALL provide `CloseUnresolvedToolCalls`. It SHALL return a copy of the messages in which each non-provider-executed tool call with neither a tool result before the next user or system message nor a tool approval request has a tool-role error result with caller-supplied text. It SHALL NOT modify its input or change default execution gating, response messages or prompt validation. This opt-in Go extension has no upstream equivalent.

#### Scenario: A step cut at the output limit continues

- **WHEN** a step ends with finish reason `length` after a complete local tool call and the caller applies the helper to the conversation
- **THEN** the next `StreamText` call SHALL invoke the model without `MissingToolResultsError`
- **AND** the prompt SHALL carry an error-text tool result for that call

#### Scenario: A new result follows its call

- **WHEN** an unresolved call's assistant message is followed by a tool message
- **THEN** the helper SHALL append the new result to that tool message
- **AND** otherwise it SHALL insert a new tool message directly after the assistant message

#### Scenario: A late result does not resolve a call

- **WHEN** a tool result for a call appears only after a later user message
- **THEN** the helper SHALL close the call before that user message and keep the later result

#### Scenario: Settled calls stay unchanged

- **WHEN** a call has a tool result, a tool approval request, or `ProviderExecuted` set
- **THEN** the helper SHALL leave it unchanged

#### Scenario: The input is not modified

- **WHEN** the helper closes a call
- **THEN** the caller's messages and their content SHALL stay unchanged
