## MODIFIED Requirements

### Requirement: Mounted inbound API conformance

The Gateway conformance harness SHALL check official mounted API clients independently of ProviderWire parity, reporting case, client and version, inbound/native dialect, host, candidate, source, selector and verdict. Matching-dialect cases SHALL use immutable native captures and independently generated direct SDK response and request expectations. Required inventory SHALL be independent of golden existence.

#### Scenario: Same Chat stream through two official clients

- **WHEN** the inbound inventory selects a recorded single-stream native Chat case
- **THEN** both pinned official OpenAI SDKs invoke the mounted platform test host using offline replay of the unmodified recording
- **AND** the harness compares assembled response and terminal evidence with the direct official SDK capture, and the translated native request with the request the direct SDK actually sent
- **AND** it checks the outbound credential by role and does not claim Grafana image or live provider evidence

#### Scenario: Direct expectation generation

- **WHEN** a contributor explicitly generates inbound expectations for a matching native dialect
- **THEN** the pinned official SDK calls the native replay directly without routing through the Gateway
- **AND** expectations record the SDK pin and the exact fixture input, config and request digests
- **AND** generation does not modify native recordings or use UI expectations as a vendor API oracle
- **AND** CI replay never writes inputs or expectations

#### Scenario: Selective execution

- **WHEN** a contributor selects a lane, scenario, client, backend or exact row
- **THEN** the report identifies the selector and the selected scope
- **AND** a lane-complete or narrower result does not represent full Gateway conformance

#### Scenario: Incomplete execution

- **WHEN** any selected required row is missing, duplicated, fails or never invokes its client
- **OR** an applicable input or expectation is missing or stale, or requests are incomplete, extra, or do not consume the full capture
- **THEN** the selected run fails
- **AND** the report retains the observed failure stage and bounded sanitized diagnostics where available

#### Scenario: Independent evidence

- **WHEN** mounted inbound evidence is available alongside ProviderWire parity
- **THEN** neither replaces the other or the independent direct suite
- **AND** adding the initial inbound rows does not remove the existing required Chat command contract
