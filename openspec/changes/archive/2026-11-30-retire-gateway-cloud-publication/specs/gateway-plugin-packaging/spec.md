## MODIFIED Requirements

### Requirement: Validated package artifact
CI SHALL build and validate the plugin package on pull requests and eligible pushes, run the frontend end-to-end tests against it in a pinned Grafana, and SHALL retain the validated package of eligible pushes as a workflow artifact.

#### Scenario: End-to-end failure
- **WHEN** the frontend end-to-end tests fail against the packaged plugin
- **THEN** CI SHALL fail and no package artifact SHALL be retained for that revision

#### Scenario: Validator failure
- **WHEN** plugin package validation fails for a revision
- **THEN** CI SHALL fail and no package artifact SHALL be retained for that revision

## ADDED Requirements

### Requirement: Common backend build entrypoint
One plugin build entrypoint SHALL build the Linux amd64 and arm64 backend executables and add the license inventory and `SOURCE_REVISION` to an already built frontend package. Local builds and repository CI SHALL both use it, so every package has the same contents.

#### Scenario: CI workflow build
- **WHEN** repository CI builds the backend
- **THEN** it SHALL use the same entrypoint as a local build and include the license inventory and `SOURCE_REVISION`

#### Scenario: Frontend not built
- **WHEN** the build entrypoint runs before the frontend package exists
- **THEN** it SHALL fail without producing a partial package

## REMOVED Requirements

### Requirement: Single backend build entrypoint
