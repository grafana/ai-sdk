## ADDED Requirements

### Requirement: Recorded Messages inbound evidence

The Gateway conformance harness SHALL discover applicable native Anthropic
recordings without consulting generated expectations. A report SHALL identify
inputs excluded by the supported profile. Replay SHALL fail for a missing or
stale expectation, or an incomplete, extra or unconsumed native exchange.

#### Scenario: Matching-dialect direct and mounted replay

- **WHEN** an applicable Messages recording is exercised
- **THEN** the same immutable response input is used for direct official SDK generation and mounted official SDK replay
- **AND** the harness compares assembled messages, usage and terminal lifecycle and checks the translated native request and credential role
- **AND** any catalog model ID difference is asserted separately from the native model identity

#### Scenario: Recorded client-tool continuation

- **WHEN** an applicable recording contains numbered client-tool turns
- **THEN** each continuation uses the assistant calls and IDs observed from the real SDK and the corresponding fixture-owned tool-result data
- **AND** the harness requires one completed SDK exchange and one native request for every original response input

#### Scenario: Unavailable or unsupported evidence

- **WHEN** a fixture exercises unsupported settings, content or operations for this profile
- **THEN** the harness reports the exclusion and does not substitute an invented provider response or an upstream import as recorded evidence
