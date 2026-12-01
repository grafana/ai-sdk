## ADDED Requirements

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

## MODIFIED Requirements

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

## REMOVED Requirements

### Requirement: Gateway application release

**Reason**: A Gateway release tag identifies a consumable Go module, not a plugin release.
**Migration**: Gateway joins the shared module release once explicitly enabled. Existing plugin delivery uses validated main revisions and its independent catalog workflows.
