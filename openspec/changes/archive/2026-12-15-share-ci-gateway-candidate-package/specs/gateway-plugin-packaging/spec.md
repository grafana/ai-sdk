## MODIFIED Requirements

### Requirement: Validated package artifact
CI SHALL build and validate the plugin package on eligible pull requests, merge groups and pushes, run frontend end-to-end tests against that package in a pinned Grafana, and retain the validated package only on eligible canonical main pushes. A temporary same-run handoff SHALL NOT be treated as a validated or release artifact.

#### Scenario: End-to-end failure
- **WHEN** the frontend end-to-end tests fail against the packaged plugin
- **THEN** CI SHALL fail and no validated package artifact SHALL be retained for that revision

#### Scenario: Validator failure
- **WHEN** plugin package validation fails for a revision
- **THEN** CI SHALL fail and no validated package artifact SHALL be retained for that revision
