## MODIFIED Requirements

### Requirement: Packaged licensing and source attribution
The package SHALL include the Gateway AGPL license and notice, applicable Apache licensing for linked SDK modules, a per-platform inventory of linked Go modules with their license and notice files, and the licenses of bundled frontend dependencies. Packages built by CI SHALL be attributed to the commit checked out for the workflow run; other builds SHALL be marked as unverified development builds.

#### Scenario: CI package attribution
- **WHEN** a package is built in CI from a checkout whose HEAD equals the workflow run's commit
- **THEN** its `SOURCE_REVISION` SHALL be that full commit SHA, and it SHALL include the required license and notice files

#### Scenario: CI package attribution for a commit-suffixed version
- **WHEN** CI builds a package whose version ends in `+` followed by a full commit SHA
- **THEN** packaging SHALL require that SHA to equal checkout HEAD and write it to `SOURCE_REVISION`, even if the workflow run's commit differs
- **AND** packaging SHALL fail if that SHA differs from checkout HEAD

#### Scenario: Unverified build
- **WHEN** a package is built outside CI, or in CI without a full commit SHA suffix from a checkout whose HEAD differs from the workflow run's commit
- **THEN** its `SOURCE_REVISION` SHALL mark it as an unverified development build

#### Scenario: Dependency inventory
- **WHEN** a backend executable is packaged for a platform
- **THEN** the package SHALL list every Go module linked into it and include each module's license and notice files
