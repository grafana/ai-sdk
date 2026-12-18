# Spec Delta

## ADDED Requirements

### Requirement: Gateway row phase timing

Packaged ProviderWire and recorded inbound conformance SHALL record phase durations as additive monotonic milliseconds in their existing row evidence. Timing SHALL NOT affect invocation, outcomes, comparisons, teardown, report summaries, or public evidence.

#### Scenario: Packaged replay row
- **WHEN** a packaged row reaches replay activation, SDK child execution, replay deactivation, comparison, or Docker log collection
- **THEN** its evidence records each observed duration separately
- **AND** SDK child duration covers observed process spawn through command settlement, not SDK CPU time

#### Scenario: Recorded inbound row
- **WHEN** an inbound row closes a ready host, tears down replay, or compares evidence
- **THEN** its evidence records each of these operations that ran separately
- **AND** cleanup internal to a failed host startup is not reported as a separate teardown
- **AND** if any SDK children spawned, their elapsed times are summed within the existing client workflow duration, not added to it

#### Scenario: Partial execution
- **WHEN** a row fails or is canceled
- **THEN** the existing row evidence retains the phase durations added by this requirement for operations that ran and settled, including failed operations
- **AND** a skipped phase or child that never spawned has no duration, rather than an inferred zero
