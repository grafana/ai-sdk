# Multi-Module Release Management

## Purpose

Define independent, reviewable release management for the AI SDK Go modules,
including Gateway when enabled, from merged commits through shared preparation,
readiness, published tags and external consumption.

## Requirements

### Requirement: Consumable Gateway module

When enabled for Go module releasing, `ai-gateway` SHALL follow the library release
contract in this capability and use `ai-gateway/vX.Y.Z` tags. Local replacements
SHALL remain in the repository for same-revision CI. A Gateway module release SHALL
NOT change the plugin version or initiate plugin packaging, signing, release asset
uploads or catalog publication.

#### Scenario: A distribution imports Gateway

- **WHEN** a separate module requires a published Gateway tag
- **THEN** it can build an importer of Gateway's public backend package using published first-party requirements without local replacements

#### Scenario: Gateway tag publishes

- **WHEN** the publisher releases an authorized Gateway module candidate
- **THEN** it creates the Go module tag and its ordinary GitHub Release after the co-released prerequisites
- **AND** the plugin version and catalog workflows are unaffected

### Requirement: Pull-request-title-derived release intent

The release system SHALL derive each module's release from the Conventional
Commit subject produced by squash-merging the pull request title, without a
separate hand-written intent artifact. `refactor` commits SHALL release the
modules they touch.

#### Scenario: Fix commit in one module

- **WHEN** a pull request titled `fix: ...` touches only `providers/openai` and is squash-merged
- **THEN** only the OpenAI provider is released, with a patch-level bump

#### Scenario: Cross-module change

- **WHEN** a squash-merged pull request touches both the root module and a provider
- **THEN** both modules are released from that commit

#### Scenario: Non-releasing change

- **WHEN** the squash-merged pull request title uses a non-releasing type such as `chore`, `ci`, or `test`
- **THEN** no module is released

#### Scenario: Unparsable pull request title

- **WHEN** a pull request title is not a Conventional Commit
- **THEN** a required check fails before the pull request can reach the release history

#### Scenario: Refactor commit

- **WHEN** a squash-merged pull request titled `refactor: ...` touches root source
- **THEN** root is released

### Requirement: Independent Go module versions

The release system SHALL track each published module's version independently and
SHALL generate tag names that the Go tool can resolve for the module's
repository directory.

#### Scenario: Root module tag

- **WHEN** the root module is released
- **THEN** its tag has the form `vX.Y.Z`

#### Scenario: Nested module tag

- **WHEN** a provider or middleware module is released
- **THEN** its tag has the form `<module-directory>/vX.Y.Z`

#### Scenario: Never-released module

- **WHEN** a registered module has no recorded version and no existing tag
- **THEN** its first release uses the registered initial version

### Requirement: Reviewable release pull request

The release system SHALL propose all eligible pending Go module releases together
in one release pull request containing their calculated versions, generated
changelog entries, the updated version manifest and the co-released first-party
requirement updates. After activation, merging a validated release pull request
SHALL create one tag and GitHub Release per released module.

#### Scenario: Pending release

- **WHEN** release-worthy commits for several libraries land on the default branch
- **THEN** one library release pull request is created or refreshed with every pending library's version, changelog and requirement updates

#### Scenario: Pending Gateway release

- **WHEN** release-worthy Gateway changes land on the default branch, and Gateway is enabled
- **THEN** Gateway is proposed in the same release PR as any other eligible pending Go modules
- **AND** its version is independent of the other modules' versions

#### Scenario: Publication

- **WHEN** the library release pull request is merged
- **THEN** each released library is tagged at the merge commit and receives its own GitHub Release

#### Scenario: No pending release

- **WHEN** no release-worthy commit has landed since the last release
- **THEN** no release pull request is proposed and no tag is created

### Requirement: Artifact-specific release readiness

Ordinary source pull requests and library release pull requests SHALL build and
test every module with same-revision first-party source through local
replacements. A library release pull request's CI SHALL be the behavioral
evidence for the released versions. Readiness SHALL NOT resolve first-party
prerequisites through the public proxy or require a prerequisite tag to contain
the prerequisite's current source.

#### Scenario: Root release while downstream source waits

- **WHEN** root and a provider that uses unreleased root behavior both have pending releases
- **THEN** the release pull request validates both against same-revision source and releases them together

#### Scenario: Stale prerequisite behavior

- **WHEN** a released library's first-party requirement would otherwise lag the prerequisite source it was tested with
- **THEN** release preparation updates the requirement to the version released or already tagged from that source

#### Scenario: Verified release identity and current candidate

- **WHEN** a release manifest version changes
- **THEN** readiness verifies the dedicated App, canonical repository, generated branch, released components, generated-file footprint and exact current-base merge candidate
- **AND** a mutable label alone cannot authorize publication

#### Scenario: Library dependency progression

- **WHEN** root or a provider library publishes
- **THEN** dependent requirements already equal the published version
- **AND** no follow-up requirement update or Renovate pull request is needed

### Requirement: Fail-closed activation

Library release automation SHALL remain disabled until artifact-specific readiness,
required-check protection, current-candidate authorization and App prerequisites are
reviewed. Activation SHALL account for already-merged pending release pull requests.
Published tags SHALL remain immutable. Plugin delivery SHALL remain independent
of Go module activation and SHALL NOT gate it.

#### Scenario: Incomplete Gateway integration

- **WHEN** Gateway Go module releasing is not approved or the plugin delivery flow does not complete
- **THEN** independently verified libraries can still publish after their prerequisites and explicit approval
- **AND** catalog publication follows the independent `gateway-plugin-publication` capability

### Requirement: Publishable module validation

The release system SHALL validate that every published Go module is registered
for release, that its configured tag resolves for the Go tool, and that its only
replacements are local replacements of registered first-party modules.

#### Scenario: Unregistered public module

- **WHEN** a public nested-module `go.mod` exists without a release configuration entry
- **THEN** release validation fails and identifies the missing module

#### Scenario: Unresolvable tag shape

- **WHEN** a nested module's configured tag would not begin with its repository directory
- **THEN** release validation fails

#### Scenario: Local replacement

- **WHEN** a published module replaces a third-party module, a first-party module outside its registered directory, or Gateway
- **THEN** release validation fails

### Requirement: Prerelease lifecycle

The release system SHALL keep releases in a configured prerelease channel and
SHALL graduate to stable versions only through a reviewed configuration change.

#### Scenario: Continue the alpha channel

- **WHEN** the current version is `v0.1.0-alpha.1` and a release-worthy commit lands
- **THEN** the next version is `v0.1.0-alpha.2` and its GitHub Release is marked as a prerelease

#### Scenario: Graduate to stable

- **WHEN** the prerelease setting is disabled and a release-worthy commit lands
- **THEN** the next version drops the prerelease suffix

### Requirement: Authentic library release candidate

Library readiness SHALL verify immutable release bot and repository identities, the
changed component versions, and matching title/body/manifest versions for every released
component. The footprint SHALL contain only regular files: the manifest, released
changelogs with preserved history, and `go.mod` files changing only first-party
requirements to the candidate manifest versions. Release-looking PRs without a manifest
update SHALL fail; ordinary source PRs keep their candidate-source gates.

#### Scenario: Inconsistent generated release

- **WHEN** release metadata disagrees with the generated version, changelog or requirement updates of any released component
- **THEN** library readiness fails without authorizing publication

#### Scenario: Release without a version update

- **WHEN** a release-looking PR leaves the version manifest unchanged
- **THEN** it fails rather than being classified as an ordinary source PR

#### Scenario: Combined release body

- **WHEN** the library release pull request releases several components
- **THEN** its body contains exactly one release notes section per released component, each matching that component's manifest version and changelog entry
- **AND** each component's GitHub Release uses that section's notes unchanged, including text that resembles HTML

#### Scenario: Edited module file

- **WHEN** a release pull request changes a `go.mod` line other than a first-party requirement, or changes a `go.sum` file
- **THEN** library readiness fails

### Requirement: Current library candidate validation

Library readiness SHALL require a clean checkout merging the exact live release
head and current canonical base. It SHALL recheck live metadata and canonical main
after validation and reject changes during the run. A successful check SHALL NOT
replace required-check/current-base protection or post-merge authorization.

#### Scenario: Main advances during validation

- **WHEN** canonical main advances while library readiness runs
- **THEN** the stale candidate fails the final current-base check

#### Scenario: Candidate changes during validation

- **WHEN** the release head or release metadata changes while readiness runs
- **THEN** the run fails and requires validation of the new candidate

### Requirement: Frozen merged-library candidate inventory

Authorization SHALL operate on a complete, frozen inventory of pending merged library releases. Each record SHALL identify the canonical repository, component, version, tag, PR, release head, merge revision, merge parent, tree and generated metadata. Discovery failures, ambiguous candidates and unsupported components SHALL NOT yield authorization. New arrivals SHALL require a later inventory.

#### Scenario: Candidate arrives during validation

- **WHEN** another release PR merges after the inventory is frozen
- **THEN** it is absent from the current authorization results and cannot enter the approved set

#### Scenario: Partial discovery

- **WHEN** candidate discovery fails before all requested pages are read
- **THEN** the run fails without emitting an approved set from the partial inventory

#### Scenario: Conflicting candidates

- **WHEN** multiple pending candidates claim the same component or tag
- **THEN** those candidates are blocked with an explicit ambiguity reason

### Requirement: Authentic merged-library identity and tree

Authorization SHALL verify immutable release App and repository identity, a signed release head, canonical main ancestry, the generated component changes and consistent version/notes/tag metadata for the selected component. The supported squash revision SHALL have one parent and the same complete tree as the successfully validated PR candidate; its parent SHALL match that candidate's validated base. Missing proof SHALL block authorization.

#### Scenario: Merge bypass includes new source

- **WHEN** a release merges after its validated base becomes stale, or its merged tree differs from the validated candidate tree
- **THEN** authorization fails even if the old PR checks succeeded

#### Scenario: Post-merge metadata edit

- **WHEN** the PR title or release body no longer matches retained validated metadata and merged generated files
- **THEN** authorization fails instead of constructing new release contents from the edited metadata

#### Scenario: Delayed authorization

- **WHEN** newer commits land after a valid release squash merge
- **THEN** authorization validates the frozen merge and its parent rather than substituting current main
- **AND** the merge must remain reachable from canonical main

#### Scenario: Unsupported merge history

- **WHEN** merge topology or retained evidence cannot establish the supported squash candidate identity
- **THEN** the candidate is blocked without modifying history or repository protections

#### Scenario: Component outside the validated release

- **WHEN** a discovered candidate's component or version is absent from the retained readiness evidence
- **THEN** authorization blocks that candidate

### Requirement: Revision-bound source and readiness evidence

Authorization SHALL require successful applicable source jobs from the expected canonical workflow at the exact merged revision and authentic PR-readiness evidence bound to the tested head/base/tree and metadata. Missing, expired, stale, skipped, cancelled, failed or unrelated evidence SHALL NOT count as success. Candidate files SHALL NOT replace the trusted authorization tooling.

#### Scenario: Check name spoofing or wrong revision

- **WHEN** a successful check has the right display name but the wrong workflow, repository, event, revision or run identity
- **THEN** it cannot authorize the candidate

#### Scenario: Missing historical readiness evidence

- **WHEN** a merged release has no verifiable retained readiness record
- **THEN** it is blocked and requires an explicit later recovery disposition

#### Scenario: Fresh library prerequisite validation

- **WHEN** authorization evaluates a library
- **THEN** each of its first-party requirements is an existing canonical tag at an ancestor of the merge revision or a component released by the same merge
- **AND** the per-module source jobs at the merged revision cover that library

### Requirement: Independent library authorization decisions

Authorization SHALL report each unambiguous library candidate separately. A
selected library's own failure SHALL block that candidate and every library of
the same release that requires it, directly or transitively; it SHALL NOT block
other ready candidates. Existing candidate-source checks SHALL remain required.

#### Scenario: Root ready and provider blocked

- **WHEN** root passes authorization while a provider of the same release fails
- **THEN** root is approved in the report and the provider is blocked with its own reason
- **AND** libraries requiring the blocked provider are blocked with the provider as reason

#### Scenario: Gateway is selected

- **WHEN** a merged Gateway module candidate is selected
- **THEN** it requires the same provenance and source evidence as the other libraries and successful Gateway source tests at the squash revision
- **AND** a missing plugin publication result does not block it

### Requirement: Read-only authorization boundary

The authorization mode SHALL perform no GitHub mutations, tag writes, release publication or activation changes. Its report SHALL identify the immutable candidates, evidence and tooling revision, and state that it grants no standing publication permission. Changed metadata, evidence or tag state SHALL invalidate a previous decision; future publication SHALL revalidate rather than trust an editable report.

#### Scenario: Tag already exists

- **WHEN** a candidate tag or corresponding release already exists, or its state cannot be verified
- **THEN** this slice blocks authorization and reports that publication recovery is outside its scope

#### Scenario: Evidence changes during validation

- **WHEN** candidate metadata, relevant run attempt or tag state changes before the final recheck
- **THEN** the affected candidate is not approved

#### Scenario: Attempted publication

- **WHEN** the authorization driver attempts a remote mutation or publication API
- **THEN** the transport rejects it and no tag, release, label or PR mutation occurs

### Requirement: Bounded library publication

Publication SHALL use only freshly authorized candidates from one frozen inventory. Each mutation SHALL match the selected candidate's immutable tag, revision and generated release metadata. Publication SHALL NOT rescan for additional candidates or accept a saved report as authorization. A library SHALL be tagged only after every co-released prerequisite was tagged. Unrelated blocked candidates SHALL retain independent outcomes.

#### Scenario: Late candidate arrival

- **WHEN** another candidate arrives after discovery
- **THEN** publication does not include it in the current batch

#### Scenario: Evidence changes before a write

- **WHEN** PR metadata, required evidence, ancestry or expected tag state changes
- **THEN** the candidate's next mutation is blocked

#### Scenario: Unrelated provider is blocked

- **WHEN** a provider is blocked but root validates
- **THEN** root proceeds to its bounded publication operations

#### Scenario: Co-released prerequisite fails to publish

- **WHEN** a co-released prerequisite cannot be tagged in the current run
- **THEN** its dependents are not tagged and a later run retries them after the prerequisite publishes

### Requirement: Immutable library publication recovery

Publication retries SHALL revalidate the original candidate and inspect canonical tag and release state. Matching partial publication MAY finish without modifying existing tags or releases. Conflicting or unverifiable state SHALL block writes. Completed releases SHALL not be recreated; lifecycle completion SHALL remain discoverable after partial failure. A release pull request's lifecycle labels SHALL move only after every library it released is published.

#### Scenario: Tag created and release failed

- **WHEN** a previous attempt created the exact candidate tag but no release
- **THEN** retry creates only the missing release after fresh validation
- **AND** the tag is never moved

#### Scenario: Release exists with incomplete labels

- **WHEN** the exact candidate release exists but lifecycle labeling failed
- **THEN** retry completes labels without recreating or editing the release

#### Scenario: Conflicting existing tag or metadata

- **WHEN** a tag resolves elsewhere or release metadata disagrees with the candidate
- **THEN** publication and recovery fail without modifying that state

#### Scenario: One library of a combined release is blocked

- **WHEN** some libraries of a merged release pull request publish and another is blocked
- **THEN** the pull request keeps its pending label so a later run rediscovers the blocked library
- **AND** the published libraries are recovered without new writes on that run

### Requirement: Serialized inactive publication integration

The publication entrypoint SHALL remain disabled until separate activation approval. The integration SHALL serialize candidate writes, reject overlapping invocations and preserve the canonical workflow's non-cancelling concurrency boundary. The read-only authorization command SHALL retain its no-mutation behavior and existing-tag rejection.

#### Scenario: Invocation before activation

- **WHEN** the publication command is invoked before activation
- **THEN** it refuses before credentials or network operations

#### Scenario: Overlapping invocation

- **WHEN** another publication invocation is already executing in the process
- **THEN** the second invocation fails without writes

#### Scenario: Read-only authorization sees an existing tag

- **WHEN** read-only authorization sees any existing candidate tag
- **THEN** it remains blocked regardless of publisher recovery support

### Requirement: Explicit staged library activation

Library automation SHALL require explicit activation on canonical main pushes and
verified protection settings. Root bootstrap SHALL select only the retained
initial root candidate. `libraries` SHALL exclude Gateway; `libraries-and-gateway`
SHALL include eligible Gateway module releases. An absent or unknown mode SHALL
prevent writes. When main advanced since the run started, preparation SHALL be
skipped without failing the run.

#### Scenario: Root bootstrap

- **WHEN** root mode is selected
- **THEN** only the retained bootstrap root candidate can publish
- **AND** no additional release PR is prepared

#### Scenario: Library progression

- **WHEN** `libraries` mode is selected and one component remains blocked
- **THEN** other independently valid libraries can publish and prepare releases
- **AND** Gateway release readiness does not pass, and Gateway is not prepared or published

#### Scenario: Gateway is turned off during recovery

- **WHEN** a merged mixed release has unpublished Gateway work and the next run selects `libraries`
- **THEN** the publisher can finish the other libraries but retains the PR's pending label for Gateway recovery
- **AND** a finished library with a matching published tag and release can continue to its next version

#### Scenario: Missing protections

- **WHEN** strict source/readiness checks or immutable tag protections cannot be verified
- **THEN** activation refuses all release writes

#### Scenario: Main advanced during the run

- **WHEN** another commit lands on main while a release run waits for its source checks
- **THEN** the run publishes its frozen inventory, skips preparation with a notice and succeeds unless a candidate is blocked
- **AND** the run for the newer push prepares the release pull request

### Requirement: Co-released first-party requirements

Release preparation SHALL set every first-party requirement in every tracked
`go.mod` to the candidate manifest version of the required module, or its
registered initial version if it has never been released, in the same release
pull request. Every first-party requirement of a released library SHALL be an
existing canonical tag or a version released by the same pull request. These
updates SHALL NOT change `go.sum` files and SHALL NOT create release intent.

#### Scenario: Provider uses unreleased root behavior

- **WHEN** root and a provider both have pending releases and the provider uses root behavior that no root tag contains
- **THEN** the release pull request releases both and the provider requires the co-released root version

#### Scenario: Unreleased dependent

- **WHEN** root is released and a dependent library has no pending release
- **THEN** the dependent's requirement is updated to the new root version without releasing the dependent

#### Scenario: Requirement on an unreleased module

- **WHEN** a released library requires a first-party version that is neither tagged nor released by the same pull request
- **THEN** library readiness fails

### Requirement: Post-publication proxy verification

After a library GitHub Release is published, a separate read-only workflow SHALL
resolve the version through the public Go proxy and checksum database in a fresh
cache, with no replacements, build an external consumer and run deterministic
tests. It SHALL wait for the version and its first-party requirements for a
bounded time and SHALL be rerunnable. Failure SHALL be reported for a fix-forward
release and SHALL NOT move or delete tags.

#### Scenario: Published library verified

- **WHEN** a library tag is created
- **THEN** an external consumer of that version builds and passes its consumer scenarios through the public proxy

#### Scenario: Published Gateway verified

- **WHEN** a Gateway module version is published
- **THEN** a fresh external module builds against that exact proxy-resolved Gateway version without replacements
- **AND** its downloaded source builds and passes credential-free Go tests in a temporary copy with all replacements removed and workspaces disabled

#### Scenario: Published library fails as a consumer

- **WHEN** the new version fails to resolve, build or pass its consumer scenarios through the public proxy
- **THEN** the verification workflow reports the failure and the tag is left unchanged

#### Scenario: Proxy has cached a missing version

- **WHEN** the proxy still answers that a just-tagged version or one of its first-party requirements is unknown
- **THEN** verification waits and retries until it resolves or the bounded wait ends
