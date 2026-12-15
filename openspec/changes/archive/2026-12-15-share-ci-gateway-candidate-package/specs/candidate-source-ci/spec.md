## MODIFIED Requirements

### Requirement: Shared conformance checks have one CI execution owner

When required source CI selects conformance work, it SHALL invoke the conformance TypeScript typecheck and full tagged Go conformance suite once, in the direct conformance job. That job SHALL also run the unique TypeScript harness and Vertex fixture replay, each with a separate required outcome. The independent Gateway job SHALL run the packaged matrix and recorded inbound freshness and replay checks. The required `conformance-test` status SHALL succeed only when both jobs succeed.

#### Scenario: Source conformance is selected

- **WHEN** the workflow takes the source path
- **THEN** the direct and Gateway jobs SHALL run independently of each other with no shared-check handoff
- **AND** the Gateway job SHALL NOT repeat the direct job's typecheck or tagged Go suite

#### Scenario: A conformance job does not succeed

- **WHEN** either conformance job fails, is cancelled, or is skipped
- **THEN** the aggregate SHALL NOT report success

## ADDED Requirements

### Requirement: Packaged Gateway checks share one CI candidate

Eligible pull request, merge group and main CI SHALL use one clean candidate plugin build for package validation, packaged ProviderWire replay and browser tests. Each package consumer SHALL verify attribution to the current run, attempt and checked-out candidate revision and verify payload integrity in its staging. The separately built race-enabled inbound host SHALL remain mandatory.

#### Scenario: Same package across checks

- **WHEN** CI runs the full source path
- **THEN** the package validator, packaged replay and browser tests SHALL exercise the same frontend and backend package, with the replay selecting the binary for its Grafana platform
- **AND** the direct suite, unique harness and Vertex witness SHALL be eligible independently of package production

#### Scenario: Missing or invalid candidate

- **WHEN** the candidate package is missing, has an incorrect run, attempt or revision, or the archive or staged bytes fail verification
- **THEN** the affected package check SHALL fail without building a replacement
- **AND** a missing or invalid artifact SHALL NOT be retained as a validated plugin package
- **AND** CI SHALL keep available diagnostics and shall not suppress independently eligible tests

#### Scenario: Direct assertion fails

- **WHEN** dependencies were installed successfully but a direct conformance or unique harness assertion fails
- **THEN** CI SHALL preserve the assertion's failure and run the remaining independently eligible checks unless cancelled
