## ADDED Requirements

### Requirement: Chat protocol migration evidence

The mounted inbound suite SHALL preserve the client and native backend combinations exercised by the standalone Chat protocol contracts, with independently observable SDK and native-request assertions. The migration ledger SHALL map each migrated assertion to its replacement row and verification evidence. The standalone Chat check SHALL remain required during shadow validation.

#### Scenario: Native tool-result linkage

- **WHEN** an official Chat SDK consumes a tool call and returns its result on the next turn
- **THEN** the row verifies the call and result at the SDK boundary and the matching call identifier and result at the native boundary
- **AND** a mismatched native result identifier fails the row even if the SDK receives its expected final text

#### Scenario: Candidate-scoped shadow validation

- **WHEN** migrated protocol rows run in candidate validation
- **THEN** results for the unified and standalone suites identify the same candidate revision
- **AND** the unified suite does not replace the required standalone check
