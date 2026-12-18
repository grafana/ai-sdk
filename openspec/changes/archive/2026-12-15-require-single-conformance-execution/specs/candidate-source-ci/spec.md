# Spec Delta

## ADDED Requirements

### Requirement: Shared conformance checks have one CI execution owner

When required source CI selects conformance work, it SHALL invoke the conformance TypeScript typecheck and full tagged Go conformance suite once, in the direct conformance job. The independent Gateway conformance job SHALL retain its TypeScript harness, Vertex fixture replay, packaged matrix and recorded inbound freshness and replay checks. The required `conformance-test` status SHALL succeed only when both jobs succeed.

#### Scenario: Source conformance is selected

- **WHEN** the workflow takes the source path
- **THEN** the direct and Gateway jobs SHALL run independently of each other with no shared-check handoff
- **AND** the Gateway job SHALL NOT repeat the direct job's typecheck or tagged Go suite

#### Scenario: A conformance job does not succeed

- **WHEN** either conformance job fails, is cancelled, or is skipped
- **THEN** the aggregate SHALL NOT report success
