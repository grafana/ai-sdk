## ADDED Requirements

### Requirement: Enrolled native inbound captures

The existing mounted inbound conformance job SHALL replay enrolled capture bundles without provider credentials or network access to providers, preserving their native response bytes and HTTP metadata.

#### Scenario: Replay independent evidence

- **WHEN** an enrolled case runs
- **THEN** matching native direct replay verifies the SDK observation; translated assertions use the genuine native response and the adapter's mapping rules, not an observation from the Gateway alone
- **AND** the mounted runner verifies eligible translated requests and proves the SDK consumes an event before each native stream completes
- **AND** a locally rejected request must not contact the backend; the declared error comparison verifies status, type and body shape with explicit intended differences

#### Scenario: Pin a named compatibility gap

- **WHEN** a replay includes a tracked compatibility gap
- **THEN** it must observe the specific linked deviation without accepting unrelated mismatches, and an unexpected pass fails the pin
- **AND** the report distinguishes the expected failure from passing compatibility evidence
