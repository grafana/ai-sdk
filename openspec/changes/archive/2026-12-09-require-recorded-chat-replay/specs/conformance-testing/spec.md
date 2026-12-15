## ADDED Requirements

### Requirement: Required recorded Chat replay

The Gateway CI worker SHALL verify the independent direct SDK expectations and run one complete offline recorded Chat replay on the candidate checkout. Its result SHALL contribute to required conformance without replacing the direct, ProviderWire, or standalone Chat checks.

#### Scenario: Required source candidates

- **WHEN** CI validates a source pull request, a merge group, or a push to the default branch
- **THEN** it checks every discovered recorded Chat expectation and runs the full mounted inbound lane without external provider credentials
- **AND** missing or stale expectations, failed replay, or an absent report prevent required conformance from passing
- **AND** a filtered run does not satisfy the required check

#### Scenario: Narrative-only exemption

- **WHEN** the classifier confirms a narrative-only pull request
- **THEN** CI skips recorded inbound work
- **AND** failed or unknown classification does not bypass required replay
