## ADDED Requirements

### Requirement: Versioned Gateway compatibility reporting from CI

The reporting tool SHALL produce matching human-readable and versioned machine-readable views of the evidence for a caller-selected public Gateway CI attempt. It SHALL identify the workflow attempt, execution date and result, candidate revision, selected coverage, client and version, native API and model, host and credential roles when established, and evidence origin. It SHALL NOT disclose raw diagnostic contents or infer support outside the verified scope.

#### Scenario: A required recorded inbound pass can be reproduced

- **WHEN** the CI metadata binds the archive to the selected attempt, its digest and source checkout verify, and the required recorded inbound report reconciles with its pinned rows and row witnesses
- **THEN** the generator reports the verified replay passes, with a reference to the CI attempt and immutable fixture setup
- **AND** it distinguishes the earlier official SDK acquisition from the current offline replay

#### Scenario: Evidence does not establish a pass

- **WHEN** an attempt failed, was blocked or not selected, or cannot be corroborated against its evidence
- **THEN** the report distinguishes these outcomes and does not inherit any earlier pass
- **AND** missing proof is not an unsupported-by-contract determination and an expected refusal is not feature support

#### Scenario: A different profile or host has not been admitted

- **WHEN** another protocol, route, SDK version, agent, or execution environment lacks a verified artifact contract for this report
- **THEN** the report does not treat it as covered, including the unadmitted Responses namespace test with a run-owned CA, product catalog paths, and deployments
- **AND** the report is separate from the existing conformance gates
