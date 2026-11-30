## ADDED Requirements

### Requirement: StreamText merges opaque step provider option values

When the invocation and `PrepareStep` both supply provider options, `StreamText` SHALL recursively merge paired JSON objects for the current step. Arrays, scalars and JSON null SHALL replace prior values. Members named `__proto__`, `constructor`, and `prototype` SHALL be skipped at traversed override object levels. Opaque numeric tokens SHALL be preserved.

#### Scenario: Step overrides neither round options nor persist to later steps

- **WHEN** a step changes part of a provider option object that also contains an opaque numeric value
- **THEN** the model call SHALL receive the updated object retaining the original numeric token
- **AND** later steps without overrides SHALL receive the invocation options without the first step's changes
