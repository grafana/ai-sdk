# candidate-source-ci Specification

## Purpose

Validate coordinated candidate SDK and Gateway source independently of standalone artifact readiness, while keeping publication fail-closed.

## Requirements

### Requirement: CI cache independence

Non-tag cache hits, misses or partial caches SHALL NOT change source-check
selection, module or lockfile verification, or artifact provenance.

#### Scenario: Empty or partial dependency caches

- **WHEN** non-tag CI has an empty or partial Go module cache or pnpm download store
- **THEN** the same checks SHALL run with ordinary checked dependency resolution and frozen pnpm installs

### Requirement: Required CI integrates candidate source

Required source CI SHALL build, vet, lint, test and exercise cross-language integration against candidate SDK, providers, middleware and Gateway through each module's local first-party replacements. It SHALL retain formatting, docs, license/isolation, parity/conformance, structural boundary, module-policy and manifest-aligned requirement checks. Compiling candidate code against published first-party versions SHALL NOT be a merge prerequisite.

#### Scenario: Coordinated source with older merged pins

- **WHEN** candidate root/provider/middleware/Gateway changes work together but no published first-party version contains the new behavior
- **THEN** required source checks SHALL execute and validate the candidate modules through local replacements
- **AND** requirements that differ from the manifest, forbidden reverse dependencies and real source regressions SHALL still fail their required checks

#### Scenario: ProviderWire candidate differential

- **WHEN** the required ProviderWire client differential and request-mutation controls run
- **THEN** the Go capture SHALL build and run candidate Grafana client against candidate SDK root, retaining the pinned TypeScript comparator
- **AND** every copied Go-client mutant SHALL be selected by its test harness and rejected by a semantic differential assertion, not a build/setup failure

### Requirement: The ci check covers Gateway plugin and source tests

The required `ci` check SHALL succeed only when the build and test, lint, Gateway plugin build and test, and full Gateway source test jobs all succeed. A failed, skipped or cancelled one of those jobs SHALL fail `ci`. The `ci` check SHALL NOT depend on the plugin-validation job that promotes the validated artifact.

#### Scenario: Gateway plugin or source test fails

- **WHEN** the Gateway plugin build and test job or the full Gateway source test job fails or is cancelled
- **THEN** `ci` SHALL fail, so the failure blocks merging through the required `ci` check

#### Scenario: Narrative-only pull request

- **WHEN** a narrative-only pull request skips the source work of those jobs and each reports success
- **THEN** `ci` SHALL report success

### Requirement: Required CI race-tests the Gateway stream path

Required source CI SHALL run the short tests with the Go race detector for the root module, the Gateway, and the provider and middleware modules on the Gateway stream path: anthropic, openai, openai-compatible, logger, prometheus and agentobservability. Each short-test package SHALL belong to exactly one parallel shard. The existing `race` check SHALL aggregate all shards. Go race tests SHALL NOT reuse test results.

#### Scenario: Data race in a stream-path module

- **WHEN** a short test in one of those modules triggers a data race
- **THEN** the race job SHALL fail and Gateway publication SHALL remain blocked

#### Scenario: Invalid package assignment

- **WHEN** a package in the short race inventory has no shard or appears in multiple shards
- **THEN** the coverage check SHALL fail

#### Scenario: Missing race shard result

- **WHEN** source validation is required and a race shard fails, is skipped, or is cancelled
- **THEN** the aggregate `race` check SHALL NOT succeed

#### Scenario: Narrative-only pull request

- **WHEN** a pull request is confidently classified as narrative-only
- **THEN** the `race` check SHALL report success without running race work

### Requirement: Gateway publication is independently gated

Gateway compilation against published first-party versions SHALL NOT block plugin release or main deployment. Gateway publication SHALL run only for an eligible push after that push's required CI run shows its source, manifest-aligned requirement, boundary and plugin-validation jobs succeeded for that revision. Publication SHALL NOT run inside, delay or change the conclusion of the required CI run. Deployment SHALL follow publication.

#### Scenario: Unready Gateway artifact

- **WHEN** coordinated source checks pass but Gateway could not compile against published first-party versions
- **THEN** the source PR SHALL remain eligible to merge and plugin publication MAY proceed only if the plugin package built from same-revision source, its validation and the protocol test host suites at that push SHA pass
- **AND** SDK/provider/middleware module releases SHALL still require their own release evidence

#### Scenario: Valid artifact

- **WHEN** required source checks, boundary and requirement checks, plugin package validation and protocol test host suites all pass for the same eligible push revision
- **THEN** publication MAY proceed using that revision's source, and main deployment MAY follow successful publication

#### Scenario: Failed source, image or smoke check

- **WHEN** a required candidate-source check, build, plugin validation, requirement or boundary check fails, is skipped or is cancelled
- **THEN** Gateway publication and deployment SHALL remain blocked

#### Scenario: Publication without CI evidence

- **WHEN** publication would run for a pull request, or before the push's required CI run shows every required source and plugin-validation job succeeded for that commit
- **THEN** no publication SHALL occur

#### Scenario: Release evidence is unaffected

- **WHEN** a Gateway publication runs, waits or is superseded for a `main` push
- **THEN** that push's required CI run SHALL complete and conclude exactly as it would without publication

### Requirement: Gateway publication fails closed on job state

A skipped, cancelled or failed required source or plugin-validation job SHALL NOT authorize publication or deployment.

#### Scenario: Gateway publication fails closed on job state
- **WHEN** a plugin-validation job is cancelled
- **THEN** Gateway publication and main deployment SHALL remain unauthorized

### Requirement: Release automation remains separate
A green source PR SHALL NOT authorize an SDK release or change required-check/ruleset settings. Any required-check identity change SHALL require coordinated maintainer approval without bypassing checks. SDK release automation remains owned by #245/#21.

#### Scenario: Source PR passes
- **WHEN** a coordinated source PR passes required checks
- **THEN** no SDK tag or module publication SHALL be created by this workflow

### Requirement: Gateway publication checkout and plugin validation

Plugin validation SHALL run on pull requests and eligible main pushes. On an
eligible canonical main push, plugin validation SHALL use a fresh clean checkout,
verify HEAD equals the push SHA with standard Git cleanliness checks, build the
plugin backend from `ai-gateway/go.mod` with `GOWORK=off`, check generated manifest
consistency and run plugin package validation.

#### Scenario: Gateway publication checkout and plugin validation

- **WHEN** plugin validation runs for an eligible canonical main push
- **THEN** the clean push-SHA checkout SHALL build and validate the plugin package from same-revision source and retain it as the validated artifact

#### Scenario: Gateway Go module tag

- **WHEN** an `ai-gateway/vX.Y.Z` module tag is published
- **THEN** it SHALL NOT trigger a plugin package build or artifact upload

### Requirement: Narrative-only pull requests retain required status checks

Candidate CI MAY omit source work only for a pull request confidently classified as changing only allowlisted narrative files in regular non-executable form. Documentation lint, Gateway documentation-link validation and required status reports SHALL remain. Empty, mixed, uncertain or unclassified changes and non-pull-request events SHALL take the source path.

#### Scenario: Known Gateway prose edits

- **WHEN** a pull request changes only allowlisted documentation, including content edits to the Gateway README or changes to allowlisted Gateway guides
- **THEN** source jobs SHALL report the narrative selection without compiling or running source tests, and documentation lint and Gateway documentation-link validation SHALL run

#### Scenario: Missing linked Gateway documentation

- **WHEN** a narrative pull request removes a repository document or heading linked by the Gateway overview or plugin README
- **THEN** the documentation validation SHALL fail without requiring a plugin build

#### Scenario: Packaging input or unknown change

- **WHEN** a pull request removes the fallback Gateway README, changes a file mode or changes an input outside the narrative allowlist, or the classifier cannot establish the complete diff
- **THEN** CI SHALL run source validation

### Requirement: Candidate Gateway command contracts have one required execution owner

Source CI SHALL run the existing official OpenAI Go and TypeScript client contract scenarios once against current candidate Gateway and host executables built with the Go race detector. This ownership SHALL preserve the remaining short, full and race Gateway coverage, and SHALL NOT replace ProviderWire or other integration and plugin validation.

#### Scenario: Same candidate binaries across client suites

- **WHEN** the command-contract owner runs
- **THEN** both suites SHALL share one ordinary Gateway and host build from the candidate's local module graph, with separate test processes and fixtures
- **AND** Go stack-catalog scenarios SHALL use a distinct race-enabled, test-only Gateway build with the same host
- **AND** a failed contract assertion, reported race or missing execution SHALL prevent required source success and Gateway publication

### Requirement: Required checks report on merge queue groups

Every workflow that reports a status check required by `main` SHALL trigger on merge queue groups and report the same check name. Source jobs SHALL take the source path on a merge group, and narrative-only selection SHALL NOT apply. Checks that validate pull request metadata SHALL validate it on the pull request and report success on a merge group without re-validating. Release, publication and cache-writing jobs SHALL run only for pushes to `main`.

#### Scenario: Queued pull request

- **WHEN** a pull request enters the merge queue
- **THEN** each required GitHub Actions check SHALL report a conclusion for the merge group commit, and the source jobs SHALL run their full checks

#### Scenario: Queued narrative-only pull request

- **WHEN** a pull request classified as narrative-only enters the merge queue
- **THEN** its merge group SHALL run the full source checks

#### Scenario: Merge group branch

- **WHEN** the merge queue creates or removes a temporary merge group branch
- **THEN** no release, publication or cache save SHALL run for it

### Requirement: Shared conformance checks have one CI execution owner

When required source CI selects conformance work, it SHALL invoke the conformance TypeScript typecheck and full tagged Go conformance suite once, in the direct conformance job. The Gateway harness SHALL retain its independent TypeScript harness and recorded-expectation freshness checks. The Vertex fixture replay SHALL use the same candidate build as the replay matrix. The required `conformance-test` status SHALL succeed only when these jobs succeed and the required replay inventory reconciles.

#### Scenario: Source conformance is selected

- **WHEN** the workflow takes the source path
- **THEN** direct, harness, and other binary-independent checks SHALL NOT wait for the Gateway build
- **AND** a matrix of replay jobs SHALL run the planned shards from the same build and upload available evidence even after replay failures
- **AND** the aggregate SHALL reconcile the current-attempt reports independently and preserve any job failure

#### Scenario: A conformance job does not succeed

- **WHEN** a required suite fails, is cancelled or is unexpectedly skipped, or any replay report is missing, cannot be attributed to the attempt, or fails reconciliation
- **THEN** the aggregate SHALL NOT report success

### Requirement: Verified Gateway build handoff

Candidate-source CI SHALL build the candidate's dual-architecture plugin package and Gateway replay helpers in independent jobs. Each producer SHALL publish a separate archive, and consumers SHALL verify its digest from the same workflow attempt before extraction. Package end-to-end tests SHALL NOT wait for replay helpers. Runtime loopback keys and certificates SHALL NOT be part of either archive.

#### Scenario: Candidate plugin tests and offline replay use the shared build

- **WHEN** a package or replay job consumes one of the archives
- **THEN** it SHALL reject the wrong candidate or attempt and a missing or incorrect digest before extraction
- **AND** it SHALL retain the required package validation, SDK and replay assertions, and the distinction between tagged Responses trust and ordinary replay builds

#### Scenario: A conformance-only build fails

- **WHEN** a Gateway helper required for conformance fails to build but the plugin package builds
- **THEN** required conformance SHALL fail without making independent plugin validation or retention depend on a conformance result
- **AND** the existing plugin promotion gates and artifact names and retention SHALL remain unchanged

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
