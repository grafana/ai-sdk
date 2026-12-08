## ADDED Requirements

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
- **AND** adding the initial inbound rows does not remove the existing required Chat command contract
