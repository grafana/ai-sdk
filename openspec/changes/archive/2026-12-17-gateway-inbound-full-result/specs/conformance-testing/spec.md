## ADDED Requirements

### Requirement: Full matching-dialect SDK comparison

Recorded mounted Chat Completions and Messages replay SHALL compare the complete SDK result and ordered SDK event sequence with a direct replay of the same genuine response bytes using the same pinned SDK. The acquisition projection check SHALL remain independent.

#### Scenario: An SDK observes a difference

- **WHEN** a field or event is added, missing, or changed, or events are reordered
- **THEN** the report identifies the exchange, field or event location, and expected and observed values
- **AND** the row fails unless the difference is explicitly documented and justified for that API
- **AND** supported content and tool-argument fragments are compared after merging, without discarding other fields or reordering lifecycle events

#### Scenario: A documented product defect is temporarily expected

- **WHEN** the unary Messages stop-sequence case returns `null` instead of the recorded matched sequence
- **THEN** the harness records that exact difference as a named expected failure, not an intended difference
- **AND** an unexpected pass or another mismatch fails the row

### Requirement: Published Chat Completions response validation

Mounted Chat Completions replay SHALL validate raw JSON response bodies and SSE data events against the pinned published schemas where applicable, independently of SDK parsing.

#### Scenario: The SDK accepts schema-invalid wire data

- **WHEN** the Gateway emits a Chat Completions data event or response body that violates its published schema
- **THEN** the harness reports the event or body location and fails the row even if the SDK accepts the output
