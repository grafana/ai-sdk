## MODIFIED Requirements

### Requirement: Fail-closed activation

Library release automation SHALL remain disabled until artifact-specific readiness,
required-check protection, current-candidate authorization and App prerequisites are
reviewed. Activation SHALL account for already-merged pending release pull requests.
Published tags SHALL remain immutable. Plugin delivery SHALL remain independent
of Go module activation and SHALL NOT gate it.

#### Scenario: Incomplete Gateway integration

- **WHEN** plugin delivery does not complete
- **THEN** independently verified Go modules can still publish when release automation is enabled
