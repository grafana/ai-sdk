## MODIFIED Requirements

### Requirement: Versioned Gateway compatibility reporting from CI

The reporting tool SHALL produce matching human-readable and versioned machine-readable views of the evidence for a caller-selected public Gateway CI attempt. It SHALL identify the workflow attempt, execution date and result, candidate revision, selected coverage, client and version, native API and model, host and credential roles when established, and evidence origin. It SHALL NOT disclose raw diagnostic contents or infer support outside the verified scope.

#### Scenario: A required recorded inbound pass can be reproduced

- **WHEN** the CI metadata binds the archive to the selected attempt, its digest and source checkout verify, and the required recorded inbound report reconciles with its pinned rows and row witnesses
- **THEN** the generator reports the verified replay passes, with a reference to the CI attempt and immutable fixture setup
- **AND** it distinguishes the earlier official SDK acquisition from the current offline replay

#### Scenario: An audited Responses CI summary can be admitted

- **WHEN** the caller selects the newer view and metadata and job-scoped checkout and upload receipts bind the same-repository public attempt, successful Direct replay, published archive identity and digest, and clean candidate
- **AND** the tested candidate uses a reviewed producer contract, independent of the specific run and attempt identifiers
- **AND** the body-free summary accounts for every eligible completed-stream row, matching the candidate's recorded fixture hashes and SDK pins, direct and mounted counts and credential-role checks
- **THEN** the report identifies these passes as namespace HTTPS replay verified by CI, separate from locally rechecked Chat and Messages witnesses and the overall workflow conclusion
- **AND** it identifies native-zero refusal checks as rejection evidence only
- **AND** it does not imply that the reporter reexamined raw CI inputs or that the earlier recordings were official-client acquisitions

#### Scenario: The reviewed terminal producer proves a separate boundary

- **WHEN** the reviewed terminal summary proves every required imported and synthetic SDK exchange with matching origin, HTTP, SDK, wire and interruption outcomes
- **THEN** the newer view identifies those checks separately from recorded success and refusal probes, without claiming a genuine provider incomplete acquisition
- **AND** a different-tree PR result is attributed only to the trusted checkout receipt and reviewed tested tree when the GitHub-verified merge graph binds the signed head and canonical base from the selected attempt; same-tree requirements for the original view are unchanged

#### Scenario: Evidence does not establish a pass

- **WHEN** an attempt failed, is still pending, was blocked or not selected, or cannot be corroborated against its evidence
- **THEN** the report distinguishes these outcomes and does not inherit any earlier pass
- **AND** a fork, canceled attempt, or unreviewed producer cannot establish a Responses pass
- **AND** missing proof is not an unsupported-by-contract determination and an expected refusal is not feature support

#### Scenario: A different profile or host has not been admitted

- **WHEN** another protocol, route, SDK version, agent, or execution environment lacks a verified artifact contract for this report
- **THEN** the report does not treat it as covered, including unreviewed Responses inventory, genuine provider incomplete acquisition without its own evidence, product catalog paths, and deployments
- **AND** the existing report version remains available and reporting is separate from the existing conformance gates
