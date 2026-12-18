## MODIFIED Requirements

### Requirement: Gateway replay runs the plugin package in one Grafana stack

Gateway conformance SHALL target the candidate plugin package loaded by one Grafana instance at the pinned plugin end-to-end image and reached at the Grafana App Platform route with a service account token. Plugin settings SHALL use the plugin's Grafana settings section and the repository's development feature toggles. The harness SHALL disable plugin preinstallation and update checks and SHALL NOT import the gateway implementation into reusable SDK or conformance modules.

#### Scenario: Offline plugin execution
- **WHEN** gateway conformance runs without provider credentials
- **THEN** clients call the plugin route through Grafana and the plugin calls only configured replay backends for model operations
- **AND** production provider conversion and ProviderWire handling execute without fabricated provider input files

#### Scenario: Plugin uses the same-revision package
- **WHEN** the harness runs without an explicit plugin directory
- **THEN** it builds the plugin package from the checkout for only the Linux architecture of the selected Grafana image
- **AND** the report records the package source revision and the backend's module inventory

#### Scenario: One stack serves every row
- **WHEN** the full matrix runs
- **THEN** a single Grafana stack serves all admitted rows after at most one boot per rejected provider type
- **AND** the catalog has one provider instance and replay listener per provider type and configured lane, and one public model per provider, lane and backend model

#### Scenario: Catalog mirrors the direct provider setup
- **WHEN** the harness generates the gateway catalog
- **THEN** each provider instance enables the provider settings the direct baseline uses to construct that provider, such as structured outputs for the OpenAI-compatible provider
- **AND** each public model admits exactly the union of Anthropic server-side fallback models and container skills that its fixtures request, and nothing else

### Requirement: Independent bounded gateway attempts

The harness SHALL isolate replay counters, request capture and tool state by assigning row `i` to lane `i % N` and binding each listener to its one active fixture. It SHALL bound startup, readiness, execution and teardown, and SHALL NOT terminate unrelated rows on provider setup or scenario failure.

#### Scenario: Concurrent packaged replay
- **WHEN** the full packaged matrix runs with `N` lanes
- **THEN** up to `N` rows SHALL execute concurrently, but a lane SHALL start its next row only after its current row has settled
- **AND** different lanes SHALL retain independent provider destinations and preserve native TLS and Bedrock SigV4 validation
- **AND** results SHALL reconcile against the full fixture/client inventory in its original order

#### Scenario: Missing backend support
- **WHEN** the plugin exits at startup with an explicit unsupported-type reason for a configured provider instance
- **THEN** every row of that provider fails at provider setup with the logged reason recorded
- **AND** the report states that client invocation did not occur
- **AND** the stack boots again without that provider so other provider scenarios continue

#### Scenario: Startup cause is not explicit
- **WHEN** Grafana exits before readiness without an explicit provider-configuration rejection
- **THEN** the run fails as an unclassified harness startup failure and every row is reported as not executed
- **AND** the report retains container state, bounded logs and the attempted catalog
- **AND** it does not infer provider incompatibility from an opaque process failure

#### Scenario: Stack stops during the run
- **WHEN** Grafana or the plugin stops responding after a failed row
- **THEN** remaining rows are reported as not executed due to the stopped stack

#### Scenario: Separate client replay state
- **WHEN** both clients run the same multi-step fixture
- **THEN** each starts with the first provider response and fresh tool results
- **AND** requests from one attempt cannot consume another attempt's responses

#### Scenario: Request outside its row
- **WHEN** a replay server receives a request after its row finished or before the next row starts
- **THEN** the request is refused without consuming a fixture response
- **AND** the run fails with a harness error naming the provider and the previous row, if there was one

#### Scenario: Scenario timeout
- **WHEN** a client or stream exceeds its execution deadline
- **THEN** that row fails with its stage and available evidence
- **AND** owned resources are cleaned up and subsequent attempts continue

#### Scenario: Release owned resources
- **WHEN** the run succeeds, fails, expires or is canceled, including after an ambiguous container creation failure
- **THEN** the harness SHALL release the containers, listeners, processes and staging files it owns

### Requirement: Gateway row phase timing

Packaged ProviderWire and recorded inbound conformance SHALL record phase durations as additive monotonic milliseconds in their existing row evidence. Timing SHALL NOT affect invocation, outcomes, comparisons, teardown, report summaries, or public evidence.

#### Scenario: Packaged replay row
- **WHEN** a packaged row reaches replay activation, SDK child execution, replay deactivation, comparison, or Docker log collection
- **THEN** its evidence records each observed duration separately
- **AND** SDK child duration covers observed process spawn through command settlement, not SDK CPU time

#### Scenario: Parallel Gateway conformance preparation
- **WHEN** the existing Gateway conformance job runs
- **THEN** the conformance package and inbound race binaries SHALL build concurrently with bounded compiler concurrency
- **AND** timing-sensitive checks SHALL run after the compilation barrier, while all existing checks remain required
- **AND** the job SHALL record phase durations separately without changing the release package build

#### Scenario: Failure diagnostics
- **WHEN** a packaged run completes or a row fails after invoking its client
- **THEN** the harness SHALL collect bounded container logs once for the run and separately for each failed invoked row, without collecting row-specific logs for clean passes

#### Scenario: Recorded inbound row
- **WHEN** an inbound row closes a ready host, tears down replay, or compares evidence
- **THEN** its evidence records each of these operations that ran separately
- **AND** cleanup internal to a failed host startup is not reported as a separate teardown
- **AND** if any SDK children spawned, their elapsed times are summed within the existing client workflow duration, not added to it

#### Scenario: Partial execution
- **WHEN** a row fails or is canceled
- **THEN** the existing row evidence retains the phase durations added by this requirement for operations that ran and settled, including failed operations
- **AND** a skipped phase or child that never spawned has no duration, rather than an inferred zero
