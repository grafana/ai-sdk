## ADDED Requirements

### Requirement: Omit history-loaded function definitions

The provider SHALL support `omitFromRequestTools` on function tools. True SHALL omit only the request definition while preserving output-schema treatment and local tool execution. False or absent SHALL preserve existing behavior.

#### Scenario: Selected definitions omitted
- **WHEN** an active function opts into omission
- **THEN** unary and streaming requests omit its definition
- **AND** an all-omitted set produces an empty `tools` array
- **AND** tool results still use its output schema and core calls still validate and execute it

### Requirement: History-loaded tool choice restrictions

Omitted function tools SHALL be excluded from allowed-tools selections with the registered upstream warning. Forcing an omitted function without an allowed-tools override SHALL fail before HTTP.

#### Scenario: Allow-list excludes an omitted function
- **WHEN** an allowed-tools selection includes an omitted function and a visible function
- **THEN** only the visible function is allowed and an unsupported warning identifies the omitted entry

#### Scenario: Forced omitted function
- **WHEN** tool choice forces an omitted function without an allowed-tools override
- **THEN** the provider returns an error before making an HTTP request
