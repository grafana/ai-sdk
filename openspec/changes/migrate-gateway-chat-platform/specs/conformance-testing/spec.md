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

#### Scenario: Required inventory and full inbound report

- **WHEN** the required source race check runs the mounted inbound lane
- **THEN** it verifies a fresh, successful report for the full inbound inventory from the checked-out revision
- **AND** an absent, incomplete, failed or wrong-revision report cannot satisfy the check
- **AND** the reviewed Chat IDs are required without limiting the lane to Chat

## MODIFIED Requirements

### Requirement: Mounted inbound API conformance

The Gateway conformance harness SHALL register mounted inbound API cases independently of ProviderWire parity. Each row SHALL identify the scenario, pinned client, inbound API, native backend, execution host, candidate build, evidence source and local selector. An inbound row SHALL verify both the outcome observed by the real client and the expected native request or non-invocation. Synthetic evidence SHALL be labeled and SHALL NOT substitute for direct provider or ProviderWire parity.

#### Scenario: Same Chat stream through two official clients

- **WHEN** the inbound inventory runs the synthetic Chat Completions text stream through the mounted platform test host
- **THEN** the official Go and Node OpenAI SDKs each assemble the expected text, observe one successful terminal reason and finish without a stream error
- **AND** each row checks the single translated native OpenAI Responses request, including its method, path, model, streaming flag, input and storage setting
- **AND** the report does not claim Grafana image or live provider evidence

#### Scenario: Selective execution

- **WHEN** a contributor selects a lane, scenario, client, backend or exact row
- **THEN** the report identifies the selector and the selected scope
- **AND** a lane-complete or narrower result does not represent full Gateway conformance

#### Scenario: Incomplete execution

- **WHEN** any selected required row is missing, duplicated, fails or never invokes its client
- **THEN** the selected run fails
- **AND** the report retains the observed failure stage and bounded sanitized diagnostics where available

#### Scenario: Independent evidence

- **WHEN** mounted inbound evidence is available alongside ProviderWire parity
- **THEN** neither replaces the other or the independent direct suite

### Requirement: Chat protocol migration evidence

The mounted inbound suite SHALL preserve the client and native backend combinations exercised by the original Chat protocol contracts, with independently observable SDK and native-request assertions. The migration ledger SHALL map each assertion to its replacement row and verification evidence.

#### Scenario: Native tool-result linkage

- **WHEN** an official Chat SDK consumes a tool call and returns its result on the next turn
- **THEN** the row verifies the call and result at the SDK boundary and the matching call identifier and result at the native boundary
- **AND** a mismatched native result identifier fails the row even if the SDK receives its expected final text

#### Scenario: Candidate-scoped shadow validation

- **WHEN** an inbound suite replaces existing conformance coverage
- **THEN** the migration verifies both suites on the same candidate before retiring the old invocation
- **AND** the replacement fails a representative missing-row witness before the old invocation is retired
