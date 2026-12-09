## ADDED Requirements

### Requirement: Manual production catalog promotion
Production publication SHALL require manual dispatch from canonical `main` with the full SHA of a commit that includes production publication support, passed required CI and plugin validation on a push to `main`, and has a successful ops publication run. Ops evidence SHALL identify the promoted commit independently of the dispatch head SHA and include a successful catalog job from the same attempt.

#### Scenario: Previously published commit is promoted
- **WHEN** a maintainer dispatches production promotion for a source-checked commit with successful ops publication evidence for that commit
- **THEN** the production catalog SHALL receive the signed `grafana_cloud` version with the same commit suffix and source revision as the ops version

#### Scenario: Missing or unsuccessful evidence blocks production
- **WHEN** required source checks are missing or unsuccessful, or the exact commit has no successful ops publication run with a successful ops catalog publication job
- **THEN** the plugin SHALL NOT be published to the production catalog

#### Scenario: Commit predates production publication support
- **WHEN** the selected commit predates the production publication workflow and its package source stamping
- **THEN** the plugin SHALL NOT be published to the production catalog, even if that commit has a successful ops run

#### Scenario: Dispatch head is not publication evidence
- **WHEN** an ops run's dispatch head is the requested commit but its run name does not identify that commit as the promoted input
- **THEN** that run SHALL NOT satisfy the production gate

#### Scenario: Invalid invocation blocks production
- **WHEN** production promotion is invoked outside canonical `main`, by a non-dispatch event, or without a full commit SHA
- **THEN** the plugin SHALL NOT be published to the production catalog

### Requirement: Production publication does not deploy
Production promotion SHALL use the pinned shared plugin workflow and serialize production runs without cancelling an active run. It SHALL NOT trigger deployment, change or request any version pin, create a tag or GitHub release, or publish documentation. The successful run SHALL expose the published version for a separate production rollout.

#### Scenario: Catalog publication leaves rollout unchanged
- **WHEN** production publication succeeds
- **THEN** its run summary SHALL report the version to use for a separate rollout
- **AND** publication SHALL leave all deployment pins unchanged and SHALL NOT start deployment

## MODIFIED Requirements

### Requirement: Dev-only Grafana Cloud scope
Publication on a `main` push SHALL target only the dev catalog, with the `grafana_cloud` scope, and SHALL produce a signed package. It SHALL NOT publish to the ops or prod catalogs, or create Git tags, GitHub releases or documentation releases. Apart from the dev version pin request, it SHALL NOT start or request a deployment of the plugin. Initial publication of a version to the ops catalog SHALL require manual ops promotion.

#### Scenario: Catalog targets
- **WHEN** a `main` push is published
- **THEN** the version SHALL exist in the dev catalog with the `grafana_cloud` scope and in no other catalog
- **AND** no Git tag, GitHub release or documentation release SHALL be created by the publication
- **AND** no ops or prod version pin SHALL change

### Requirement: Publication documentation
Maintainer documentation SHALL describe publication and rollout for dev and ops, and catalog-only production promotion. It SHALL cover version format, scopes, gates, pins, prerequisites and rollback for dev and ops. It SHALL NOT name private infrastructure repositories.

#### Scenario: Maintainer looks up a commit's version
- **WHEN** a maintainer follows the documentation for a merged commit
- **THEN** they SHALL be able to tell whether and under which version it was published to the dev catalog, and whether dev runs it

#### Scenario: Maintainer rolls back dev
- **WHEN** a published version misbehaves in dev
- **THEN** the documentation SHALL describe pinning an earlier published version, and that the next `main` publication replaces that pin unless the faulty commit is reverted

#### Scenario: Maintainer promotes to ops
- **WHEN** a maintainer wants ops to run a commit that dev runs
- **THEN** the documentation SHALL describe dispatching the promotion with that commit, its gates, and reviewing and merging the resulting ops pin pull request

#### Scenario: Maintainer rolls back ops
- **WHEN** a promoted version misbehaves in ops
- **THEN** the documentation SHALL describe promoting an earlier dev-published commit or pinning an earlier ops version

#### Scenario: Maintainer promotes to the production catalog
- **WHEN** a maintainer wants to publish an ops-tested commit to the production catalog
- **THEN** the documentation SHALL describe dispatching production publication with the exact ops-promoted SHA, finding the resulting version in the run, and requesting deployment separately
