## ADDED Requirements

### Requirement: Mounted Chat platform conformance

The inbound lane SHALL preserve a separately reviewed inventory of Chat row IDs. Mounted tests SHALL distinguish SDK results from native attempts and label the host and synthetic evidence. Native credential roles SHALL be verified before evidence is redacted.

#### Scenario: Held stream cancellation and host deadline

- **WHEN** the SDK cancels after observing text on a still-open native response, or the platform deadline wins over the SDK context
- **THEN** the native fixture observes an incomplete-response disconnect before harness teardown
- **AND** normal completion is not counted as disconnect evidence

#### Scenario: Catalog and namespace routing

- **WHEN** the SDK calls a saved catalog in simulated self-hosted or cloud topology
- **THEN** the named catalog uses its own native credential and model without invoking the operator backend
- **AND** a separate namespace call observes that topology's access behavior

#### Scenario: Inventory loss or extra native call

- **WHEN** a reviewed Chat row is missing from registration or results, or a row makes an unexpected native attempt
- **THEN** the inbound run fails closed and reports the missing ID or attempt

#### Scenario: Dual enforcement during migration

- **WHEN** the required source race check runs during migration
- **THEN** it requires the standalone contracts and the full inbound lane on the same checkout
- **AND** an absent, incomplete, failed or wrong-revision inbound report cannot satisfy the check
