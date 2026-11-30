# Spec Delta

## ADDED Requirements

### Requirement: Number-preserving normalization for tool JSON

Agent Observability SHALL normalize tool-call inputs and tool input schemas for recording and hook requests without rewriting JSON number literals. Normalization SHALL sort object keys and retain the last value for each decoded object name.

#### Scenario: Opaque payload stays opaque

- **WHEN** the mapper receives bytes that do not represent a complete JSON value
- **THEN** it SHALL return a copy of those bytes unchanged

### Requirement: Ordinary tool JSON comparison for hook reconstruction

Transformed tool-call inputs, tool results, and input schemas, when present as JSON, SHALL contain one complete JSON value. Comparison SHALL ignore formatting and object member order, use the last value per case-sensitive decoded name, retain array order, and compare number literals without coercion. The JSON comparison policy SHALL NOT replace provider discriminator or reconstruction checks.

#### Scenario: Equivalent tool schema or payload retains the original

- **WHEN** a normalized hook transform supplies a tool schema or retained part payload that differs only in object member order, formatting, or earlier values for a repeated decoded name
- **THEN** reconstruction SHALL keep the matched original tool or part unchanged, including its original bytes and provider fields

#### Scenario: Invalid suffix fails reconstruction

- **WHEN** a normalized transformed tool payload contains a valid value followed by another value or invalid JSON
- **THEN** middleware SHALL return `ErrHookTransformFailed` without invoking the model

### Requirement: Signed reasoning metadata is unambiguous before reattachment

Reconstruction SHALL accept original Anthropic reasoning options only if the JSON object contains exactly one `signature` member with a non-empty string value.

#### Scenario: Repeated signature member fails closed

- **WHEN** reconstruction would reattach original Anthropic reasoning options with repeated spellings of the signature member after JSON unescaping
- **THEN** middleware SHALL return `ErrHookTransformFailed` without invoking the model
