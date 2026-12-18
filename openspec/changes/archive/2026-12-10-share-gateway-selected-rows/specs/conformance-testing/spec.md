## ADDED Requirements

### Requirement: Shared selected Gateway row execution

A Gateway conformance runner SHALL accept selected rows without selecting them again. It SHALL preserve each row's identity and attribute client execution only to the spawn of the row's SDK driver. It SHALL reconcile the results with the selection and retain the primary failure stage and available diagnostics.

#### Scenario: Setup or comparison runs without an SDK client

- **WHEN** a row is skipped, rejected, or cannot start its client
- **THEN** its result does not count a client invocation and cannot pass
- **AND** later independently runnable rows continue

#### Scenario: Row or aggregate evidence cannot be saved

- **WHEN** a row's evidence write fails
- **THEN** the result records the failure without referencing unavailable evidence
- **AND** when aggregate reporting fails, the run cannot report completion successfully
