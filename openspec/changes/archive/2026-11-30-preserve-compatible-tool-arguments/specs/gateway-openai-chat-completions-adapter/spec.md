## ADDED Requirements

### Requirement: Chat output represents completed no-argument calls as an object

The native Chat output adapter SHALL represent a present blank unary argument string as `{}` for a complete function call. It SHALL NOT synthesize arguments for a missing unary input or for a partial unary result. A streamed call with a matching start and end, no accumulated argument bytes, and an empty final input SHALL use the same single `{}` argument delta as a call finalized with `{}`. Completed output SHALL still pass argument and strict-schema validation.

#### Scenario: Complete unary no-argument function

- **WHEN** a completed unary function call has a present empty or whitespace-only argument string
- **THEN** Chat emits the string `"{}"` if the declared tool accepts the empty object

#### Scenario: Streamed no-argument function

- **WHEN** a function finalizes with an empty string after an empty argument sequence
- **THEN** Chat emits exactly one `{}` argument delta
- **AND** a strict schema requiring a field still rejects successful completion

#### Scenario: Nonempty streamed fragments

- **WHEN** the accumulated argument sequence contains whitespace bytes but no JSON object
- **THEN** the adapter does not normalize those bytes into `{}` and cannot successfully complete the tool call
