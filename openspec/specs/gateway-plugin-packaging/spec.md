# gateway-plugin-packaging Specification

## Purpose
Build, license and validate the Gateway app plugin package from the `ai-gateway/` directory using same-revision workspace source for its backend.

## Requirements

### Requirement: Plugin package from the Gateway directory
The `ai-gateway/` directory SHALL be the plugin root. It SHALL contain the plugin metadata, a frontend with an overview page, the app manifest source and its committed generated outputs. The backend SHALL live in `ai-gateway/pkg`, the standard plugin backend root, and SHALL be built from there for Linux amd64 and arm64 at minimum.

#### Scenario: Package contents
- **WHEN** the plugin package is built
- **THEN** it SHALL contain the plugin metadata, frontend bundle, app manifest and backend executables for each supported platform

#### Scenario: Standard plugin tooling finds the backend
- **WHEN** standard plugin tooling tests or builds the backend from the plugin root with its default backend package
- **THEN** it SHALL test and build the Gateway plugin backend, without Gateway-specific path configuration

### Requirement: Generated manifest consistency
The generated manifest data and code SHALL be committed and regenerated from the manifest source with a pinned generator version matching the App SDK runtime. A downloaded generator release SHALL be checksum-verified before execution. Validation SHALL fail when the generator and runtime versions differ or regeneration changes committed output.

#### Scenario: Stale generated manifest
- **WHEN** the manifest source changes without regenerated outputs
- **THEN** validation SHALL fail before packaging

#### Scenario: Generator and runtime disagree
- **WHEN** the selected generator does not match the resolved App SDK runtime version
- **THEN** validation SHALL fail before packaging even if the committed output would not change

#### Scenario: Matching generator leaves current output unchanged
- **WHEN** the pinned generator is run against the committed manifest source and the generated output is current
- **THEN** regenerating the output SHALL leave the committed files unchanged

### Requirement: Packaged licensing and source attribution
The package SHALL include the Gateway AGPL license and notice, applicable Apache licensing for linked SDK modules, a per-platform inventory of linked Go modules with their license and notice files, and the licenses of bundled frontend dependencies. Packages built by CI SHALL be attributed to the commit checked out for the workflow run; other builds SHALL be marked as unverified development builds.

#### Scenario: CI package attribution
- **WHEN** a package is built in CI from a checkout whose HEAD equals the workflow run's commit
- **THEN** its `SOURCE_REVISION` SHALL be that full commit SHA, and it SHALL include the required license and notice files

#### Scenario: Unverified build
- **WHEN** a package is built outside CI, or in CI from a checkout whose HEAD differs from the workflow run's commit
- **THEN** its `SOURCE_REVISION` SHALL mark it as an unverified development build

#### Scenario: Dependency inventory
- **WHEN** a backend executable is packaged for a platform
- **THEN** the package SHALL list every Go module linked into it and include each module's license and notice files

### Requirement: Validated package artifact
CI SHALL build and validate the plugin package on eligible pull requests, merge groups and pushes, run frontend end-to-end tests against that package in a pinned Grafana, and retain the validated package only on eligible canonical main pushes. A temporary same-run handoff SHALL NOT be treated as a validated or release artifact.

#### Scenario: End-to-end failure
- **WHEN** the frontend end-to-end tests fail against the packaged plugin
- **THEN** CI SHALL fail and no validated package artifact SHALL be retained for that revision

#### Scenario: Validator failure
- **WHEN** plugin package validation fails for a revision
- **THEN** CI SHALL fail and no validated package artifact SHALL be retained for that revision

### Requirement: Common backend build entrypoint
One plugin build entrypoint SHALL build the Linux amd64 and arm64 backend executables and add the license inventory and `SOURCE_REVISION` to an already built frontend package. Local builds and repository CI SHALL both use it, so every package has the same contents.

#### Scenario: CI workflow build
- **WHEN** repository CI builds the backend
- **THEN** it SHALL use the same entrypoint as a local build and include the license inventory and `SOURCE_REVISION`

#### Scenario: Frontend not built
- **WHEN** the build entrypoint runs before the frontend package exists
- **THEN** it SHALL fail without producing a partial package

### Requirement: Notices for a custom Gateway distribution

A custom Gateway distribution SHALL be able to use the Gateway notice packager on a built plugin package and its frontend build workspace from a specified upstream source revision. The helper SHALL NOT build or publish the package or manage its overall source provenance.

#### Scenario: Custom Go command

- **WHEN** the built package contains custom Linux amd64 and arm64 backends
- **THEN** each backend inventory SHALL reflect the dependencies recorded in that binary, with their license and notice files
- **AND** the inventory SHALL exclude the custom command's main module and attribute local upstream modules to the specified upstream revision

#### Scenario: Frontend bundled from a pnpm workspace

- **WHEN** the built frontend's source maps reference installed packages, including pnpm virtual-store paths
- **THEN** the frontend inventory SHALL include those package versions and their license and notice files, rather than substitute a different installed version by name

#### Scenario: Shipped plugin

- **WHEN** the notice packager is invoked without distribution options for the shipped plugin
- **THEN** it SHALL retain the existing license layout and source-revision behavior
