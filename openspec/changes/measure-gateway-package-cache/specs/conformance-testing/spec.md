## ADDED Requirements

### Requirement: Package-input comparison preserves conformance

An opt-in Gateway package-input timing trial SHALL keep the serial test DAG and fresh dual-architecture candidate build the same in both arms. Only the treatment's package build SHALL access the isolated plugin build-object seed. The trial SHALL NOT save caches, reuse test results, or modify production checks.

#### Scenario: Compatible cache archive is available

- **WHEN** a pinned compatible plugin input archive is available at its exact writer path
- **THEN** the treatment relocates the restored objects without merging them into the native store
- **AND** native and race build paths and the complete replay evidence are unchanged

#### Scenario: An input or evidence is missing or unsafe

- **WHEN** the exact compatible seed is unavailable, a path or candidate is unsafe, or a required result or row is missing
- **THEN** the comparison fails closed and does not provide a successful timing observation
