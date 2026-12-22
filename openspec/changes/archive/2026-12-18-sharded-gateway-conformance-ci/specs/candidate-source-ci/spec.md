## MODIFIED Requirements

### Requirement: Shared conformance checks have one CI execution owner

When required source CI selects conformance work, it SHALL invoke the conformance TypeScript typecheck and full tagged Go conformance suite once, in the direct conformance job. The Gateway harness SHALL retain its independent TypeScript harness and recorded-expectation freshness checks. The Vertex fixture replay SHALL use the same candidate build as the replay matrix. The required `conformance-test` status SHALL succeed only when these jobs succeed and the required replay inventory reconciles.

#### Scenario: Source conformance is selected

- **WHEN** the workflow takes the source path
- **THEN** direct, harness, and other binary-independent checks SHALL NOT wait for the Gateway build
- **AND** a matrix of replay jobs SHALL run the planned shards from the same build and upload available evidence even after replay failures
- **AND** the aggregate SHALL reconcile the current-attempt reports independently and preserve any job failure

#### Scenario: A conformance job does not succeed

- **WHEN** a required suite fails, is cancelled or is unexpectedly skipped, or any replay report is missing, cannot be attributed to the attempt, or fails reconciliation
- **THEN** the aggregate SHALL NOT report success

## ADDED Requirements

### Requirement: Verified Gateway build handoff

Candidate-source CI SHALL build the candidate's dual-architecture plugin package and Gateway replay helpers in independent jobs. Each producer SHALL publish a separate archive, and consumers SHALL verify its digest from the same workflow attempt before extraction. Package end-to-end tests SHALL NOT wait for replay helpers. Runtime loopback keys and certificates SHALL NOT be part of either archive.

#### Scenario: Candidate plugin tests and offline replay use the shared build

- **WHEN** a package or replay job consumes one of the archives
- **THEN** it SHALL reject the wrong candidate or attempt and a missing or incorrect digest before extraction
- **AND** it SHALL retain the required package validation, SDK and replay assertions, and the distinction between tagged Responses trust and ordinary replay builds

#### Scenario: A conformance-only build fails

- **WHEN** a Gateway helper required for conformance fails to build but the plugin package builds
- **THEN** required conformance SHALL fail without making independent plugin validation or retention depend on a conformance result
- **AND** the existing plugin promotion gates and artifact names and retention SHALL remain unchanged
