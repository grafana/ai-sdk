## ADDED Requirements

### Requirement: Gateway plugin CI runs independent test workers

When source validation is selected, the complete Gateway browser suite SHALL run across independent workers using the verified candidate package. Failed workers SHALL retain their available browser reports separately. Frontend checks SHALL NOT wait for the package build. The independent plugin host suites SHALL run on eligible canonical main pushes only.

#### Scenario: Source pull request or merge group

- **WHEN** candidate-source validation is selected for a pull request or merge group
- **THEN** the existing plugin build and test check SHALL require successful package validation, frontend checks, and all browser workers
- **AND** the main-only host suites SHALL NOT run

#### Scenario: Eligible main push

- **WHEN** CI runs on an eligible canonical main push
- **THEN** the existing plugin build and test check SHALL additionally require successful host suites before retaining the candidate for promotion

#### Scenario: Narrative-only pull request

- **WHEN** a pull request is confidently classified as narrative-only
- **THEN** the browser and host workers SHALL NOT run and the existing plugin build and test and plugin-validation checks SHALL continue to report success
