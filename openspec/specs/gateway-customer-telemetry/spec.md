# gateway-customer-telemetry Specification

## Purpose

Define the Gateway's customer telemetry resolution boundary so destinations, recording policy, and ingestion authority can evolve independently without mixing customer stacks or operator telemetry. Cloud startup composes trace and metric delivery when the dedicated host-supplied write credential, approved OTLP origins, and settings read authority are configured and SDK self-observability is disabled. Recording resources are created on demand. A background publisher can independently reauthorize a specific stored destination. Self-hosted customer export requires explicit opt-in and permits only eligible stack catalog metrics.

## Requirements

### Requirement: Authorized stack attribution
Customer telemetry resolution SHALL be scoped to the stack established by Gateway authorization. Missing or refused attribution SHALL yield no customer recording plan. Resolved state belonging to a different stack SHALL be rejected without substituting an operator or default stack.

#### Scenario: Destination belongs to another customer
- **WHEN** a resolution result for authorized stack A identifies stack B
- **THEN** validation rejects that result without a fallback destination

#### Scenario: No authorized customer stack
- **WHEN** attribution is empty or access is refused
- **THEN** no customer recording plan can be validated

#### Scenario: Authorized stack catalog caller
- **WHEN** Gateway authorization grants catalog access for the verified route namespace
- **THEN** telemetry attribution retains that namespace without treating catalog credentials as ingestion authority
- **AND** a missing identity or mismatched namespace remains refused by Gateway authorization

### Requirement: Independent signal destinations
Resolution SHALL represent generation, trace, metric, and log destinations independently, including ingestion identities and credential references. Unavailable signals SHALL be explicit. A destination SHALL NOT imply product eligibility or authorize recording. Invalid destinations SHALL be rejected before transport use.

#### Scenario: Distinct ingestion identities
- **WHEN** a stack has different generation, trace, metric, and log ingestion identities
- **THEN** resolution preserves all four without substituting stack or other signal identifiers

#### Scenario: Partial availability
- **WHEN** a valid metric destination exists and generation delivery is unavailable
- **THEN** metric destination validation succeeds independently while generation delivery remains unavailable

#### Scenario: Unsafe destination
- **WHEN** a destination lacks its required identity or contains a non-HTTPS URL, URL credentials, query, or fragment
- **THEN** validation rejects it without echoing the rejected value in diagnostics

### Requirement: Separate ingestion authority
Destination and policy snapshots SHALL contain no ingestion secrets. Credential references SHALL identify a separate authority source, independently versioned from recording policy. Caller authentication and provider keys SHALL NOT be treated as ingestion credentials. Diagnostics SHALL omit raw credentials and destination values.

#### Scenario: Credential rotation
- **WHEN** an ingestion credential revision changes for the same destination and policy
- **THEN** the credential change can be distinguished without changing the policy revision
- **AND** destination and policy snapshots contain no credential material

### Requirement: Conservative default recording policy
The default policy SHALL permit only metadata-only generations and traces and a fixed, documented model-metric profile for independently eligible signals. Customer log recording SHALL default to disabled. Unknown eligibility SHALL NOT grant access. Preferences SHALL NOT override product ineligibility or mandatory service restrictions.

#### Scenario: Eligible stack with no custom preference
- **WHEN** eligibility is authoritative and the optional customer preference is absent
- **THEN** the policy selects documented defaults for eligible signals
- **AND** prompt, output, reasoning, tool payloads, raw errors, arbitrary attributes, and raw request or response data remain excluded

#### Scenario: Product eligibility differs by signal
- **WHEN** generations are ineligible but metrics are eligible
- **THEN** the policy disables generations without disabling independently eligible model metrics

#### Scenario: No customer logging producer
- **WHEN** a log destination is available under the default policy
- **THEN** customer log recording remains disabled and operator logs are not forwarded

### Requirement: Absence and policy failure are distinct
Policy evaluation SHALL distinguish absent optional preferences, explicit disablement, and lookup failure. A failure SHALL NOT select absent-preference defaults or discard a known disablement. Policy validity SHALL be explicit; expired or invalid policy SHALL NOT authorize new recording.

#### Scenario: Failed read after disablement
- **WHEN** a customer preference was disabled and its refresh fails
- **THEN** the result does not restore default recording

#### Scenario: First read fails
- **WHEN** no valid policy is available and a policy read fails
- **THEN** no customer recording plan is authorized

#### Scenario: Policy expires
- **WHEN** the current time reaches a policy's validity deadline
- **THEN** that policy cannot authorize new recording

### Requirement: Stable recording snapshots
Validated destination and policy snapshots SHALL preserve stack attribution and values when caller-owned inputs change. Policy, destination, and credential changes SHALL be independently distinguishable. Default profile changes SHALL require explicit compatibility review; upgrades SHALL NOT silently broaden content capture or metric dimensions.

#### Scenario: Input mutation
- **WHEN** a caller changes an input collection after snapshot construction
- **THEN** the validated snapshot retains its original values

#### Scenario: Policy-only update
- **WHEN** recording is disabled without changing a destination or credential reference
- **THEN** the policy revision changes independently of those destination and credential references

### Requirement: Contract introduction does not activate delivery
Introducing these contracts SHALL NOT start discovery, create customer exporters, change existing operator recording, or change inference requests, responses, or streams. The package SHALL be testable without Cloud credentials, network access, or a customer configuration resource.

#### Scenario: Existing Gateway startup
- **WHEN** the Gateway starts after the contract package is introduced
- **THEN** startup performs no new customer discovery or delivery
- **AND** existing operator telemetry and inference behavior remain unchanged

### Requirement: Demand-driven authorized resolution

The customer telemetry cache SHALL resolve only an explicitly requested authorized stack. Construction SHALL NOT enumerate customers or invoke resolvers. Invalid attribution and already-canceled requests SHALL perform no lookup. Cold requests SHALL obtain usable matching snapshots without requiring prior enrollment.

#### Scenario: Previously unseen eligible stack

- **WHEN** a caller requests telemetry resolution for a valid stack absent from the cache
- **THEN** the cache resolves its destination and policy snapshots within its lookup budget
- **AND** usable results become available to that request without a restart or configuration edit

#### Scenario: No authorized request

- **WHEN** the cache is constructed or receives empty attribution or an already-canceled context
- **THEN** it performs no customer lookup

### Requirement: Independent deduplicated lookups

Concurrent requests SHALL share at most one outstanding resolver invocation per stack and component, with destination and policy components independent. A canceled waiter SHALL stop waiting without canceling other waiters' work. One stack's resolution SHALL NOT serialize unrelated stacks behind its network wait.

#### Scenario: Concurrent first requests

- **WHEN** several requests for stack A arrive while its destination and policy lookups are pending
- **THEN** each component is invoked once
- **AND** canceling one waiter does not prevent another waiter receiving the results

#### Scenario: Another stack resolves while A waits

- **WHEN** A's destination resolver is blocked and B requests resolution
- **THEN** B can resolve independently within the resource limits
- **AND** neither result changes the other's attribution

### Requirement: Bounded metadata waiting

Metadata waiting SHALL have a finite budget and honor each request's cancellation. Cold requests with insufficient remaining deadline for the configured lookup budget and inference headroom SHALL skip telemetry lookup. Cache outcomes SHALL describe omitted telemetry without invoking, rejecting, or replaying inference.

#### Scenario: Insufficient request budget

- **WHEN** no usable snapshots exist and the request's remaining time is below the configured lookup budget plus headroom
- **THEN** the cache returns a bounded budget outcome without starting a lookup

#### Scenario: Tight deadline with a valid sibling component

- **WHEN** one component is expired and another remains valid but the request cannot afford a cold lookup
- **THEN** the valid component and its latest outcome remain available without waiting or extending validity
- **AND** the missing component reports the budget outcome and the request counts as activity for idle retention
- **AND** the incomplete result cannot authorize recording

#### Scenario: Resolver timeout

- **WHEN** a lookup reaches its budget
- **THEN** affected waiters return a timeout outcome unless canceled earlier
- **AND** a late result from that timed-out attempt cannot replace current state

### Requirement: Independent freshness and observed revocation

Destination and policy validity SHALL be tracked independently. Active entries SHALL schedule refresh before expiry when lifetime permits minimum lookup spacing. Expiry SHALL stop new recording even if refresh cannot finish in time. Transient failure SHALL NOT extend validity. Observed disablement, destination removal, or authorization denial SHALL stop new affected selections without waiting for previous expiry.

#### Scenario: Transient refresh failure

- **WHEN** an enabled snapshot's refresh fails transiently
- **THEN** it remains usable only until its original validity deadline
- **AND** no expired snapshot authorizes new recording

#### Scenario: Disablement followed by read failure

- **WHEN** a refresh returns a disabled policy and a later policy read fails
- **THEN** subsequent selections remain disabled rather than restoring the previous enabled policy or defaults

#### Scenario: A signal disappears

- **WHEN** destination refresh succeeds with a previously available signal absent
- **THEN** subsequent selections omit that signal immediately
- **AND** other valid signal destinations remain independently available

### Requirement: Bounded negative caching and diagnostics

Unavailable or disallowed results and failed lookups SHALL have bounded retry suppression. Later enablement SHALL become visible without restart. Outcomes SHALL distinguish lookup denial, invalid data, transient failure, timeout, and valid non-recording state without exposing raw errors, credentials, endpoints, or customer identifiers as diagnostic labels.

#### Scenario: Product becomes eligible

- **WHEN** a valid non-recording policy is cached and the source later permits recording
- **THEN** the cache rechecks after the configured negative refresh interval and can use the new policy

#### Scenario: Failure burst

- **WHEN** many requests arrive during retry suppression after a failed lookup
- **THEN** they do not each invoke the failing resolver
- **AND** they receive fixed outcome classifications without raw resolver diagnostics

#### Scenario: Repeated short-lived metadata

- **WHEN** a resolver repeatedly returns the same nearly expired snapshot
- **THEN** attempts respect minimum retry spacing rather than forming a tight loop
- **AND** expiry stops new recording even if retry suppression remains active

### Requirement: Bounded cache ownership and shutdown

The cache SHALL bound retained entries and outstanding resolver calls, reclaim idle entries, and stop accepting work when closed. Capacity exhaustion SHALL omit affected telemetry. Close SHALL cancel owned work and honor its supplied deadline. Late completions SHALL NOT resurrect evicted entries or publish after closure.

#### Scenario: Capacity and reclamation

- **WHEN** the cache reaches capacity and another stack requests resolution
- **THEN** it first reclaims eligible idle entries, then if still full replaces the least recently used entry whose destination and policy lookups have both completed as absent or not ready
- **AND** a later call from the displaced stack can start fresh discovery before its former retry interval elapses
- **AND** when no such entry exists it returns a capacity outcome, preserving outstanding work, usable components and retry suppression for errors

#### Scenario: Resolver ignores cancellation

- **WHEN** a resolver does not return after cancellation
- **THEN** waiters and close remain bounded
- **AND** its outstanding work remains charged to capacity rather than allowing unbounded replacement calls

#### Scenario: Close races with completion

- **WHEN** close begins while requests and resolver completions are in flight
- **THEN** new work is refused, waiters are released, and late results are ignored

#### Scenario: Repeated close after completed shutdown

- **WHEN** all cache workers have exited and close is called again with a canceled or expired context
- **THEN** close succeeds because no shutdown work remains

### Requirement: Cache introduction preserves runtime activation boundaries

Introducing the cache SHALL NOT connect it to production routes, construct exporters, or change operator telemetry or inference protocols. Its behavior SHALL be verifiable with deterministic clocks and local fake resolvers without Cloud access.

#### Scenario: Existing Gateway startup with cache code present

- **WHEN** the production Gateway starts with this package compiled
- **THEN** no customer lookup or exporter is started by the new cache code

### Requirement: Isolated delivery resources

Customer delivery resources SHALL be isolated by authorized stack, signal, destination and credential version. Shared construction SHALL NOT retain caller authentication context. Policy revision changes alone SHALL NOT rebuild unchanged transport configuration. Invalid or disallowed state SHALL NOT acquire a resource.

#### Scenario: Two customers export concurrently

- **WHEN** customers A and B acquire resources for distinct signal identities
- **THEN** their requests use only their own configured endpoints and authentication
- **AND** construction failure for A does not prevent B from acquiring

#### Scenario: Concurrent acquisition

- **WHEN** multiple requests acquire the same current binding
- **THEN** only one resource construction occurs
- **AND** cancellation of one waiting request does not cancel another waiter

### Requirement: Versioned recording leases

A recording lease SHALL retain its immutable delivery configuration until release or revocation. Permitted rotation SHALL direct new acquisitions to the replacement and retire the old resource after its last lease. Replaced bindings SHALL NOT acquire or restore retired resources. Release SHALL relinquish recording ownership and be idempotent.

#### Scenario: Credential rotation while streaming

- **WHEN** a credential version changes while an old recording lease is active
- **THEN** new leases use the new credential version
- **AND** the old lease can finish with its original configuration while still valid
- **AND** the old resource shuts down exactly once after release

### Requirement: Delivery revocation and expiry

Observed disablement, removal, invalid state or denial SHALL revoke affected current and retiring delivery resources. Expiry SHALL prevent new network export. Queued exports SHALL pass through the same authority gate; revocation SHALL cancel in-flight operations without claiming to retract already-delivered data.

#### Scenario: Disabled signal has queued records

- **WHEN** the owner publishes a disabled policy before queued records are sent
- **THEN** no new network export starts for that signal, including during shutdown
- **AND** independently allowed signals remain usable

#### Scenario: Export redirected to another destination

- **WHEN** an export response redirects or a client attempts a different configured target
- **THEN** the gated client does not forward the authenticated request

### Requirement: Bounded delivery ownership

Delivery ownership SHALL bound retained resources, construction waiting, failed-construction retries, export operations, idle lifetime and shutdown. Pending and retiring work SHALL count toward capacity until actual completion. Failures SHALL expose fixed diagnostics without raw credentials or endpoint details.

#### Scenario: Construction ignores cancellation

- **WHEN** construction exceeds its deadline but remains running
- **THEN** waiters return and the outstanding construction remains charged to capacity
- **AND** a late resource is cleaned up rather than published

#### Scenario: Close with active leases

- **WHEN** shutdown begins during recording
- **THEN** new acquisition stops and active leases have a bounded drain period
- **AND** remaining gates are revoked at the shutdown deadline
- **AND** close honors the caller deadline even if resource cleanup ignores cancellation

#### Scenario: Cleanup cannot establish teardown

- **WHEN** a resource shutdown callback returns an error
- **THEN** its export authority is revoked and its capacity remains reserved while the pool is open
- **AND** closure reports a fixed cleanup failure without raw diagnostics

### Requirement: Supported delivery lifecycle evidence

Lifecycle introduction SHALL preserve existing production inference and operator telemetry. Transport compatibility SHALL be demonstrated through a supported exporter API and local receivers; unsupported SDK cancellation or queue controls SHALL NOT be simulated as production capability.

#### Scenario: Local exporter verification

- **WHEN** the pinned OTLP HTTP exporter runs through the pool's supported client injection
- **THEN** local receivers verify serialized requests, tenant isolation, rotation and revocation
- **AND** this evidence is not presented as live Cloud authorization or ingestion proof

### Requirement: Ordered discovery publication

Accepted discovery and policy changes SHALL reach delivery authority in local acceptance order, including background changes without another model request. Requests SHALL NOT restore authority by publishing retained snapshots. Revisions SHALL remain opaque and independent signal decisions SHALL be preserved.

#### Scenario: Background disablement

- **WHEN** policy refresh disables a signal with current and retiring exporters and no subsequent request
- **THEN** both generations reject new export admissions after publication completes
- **AND** independently permitted signals remain available

#### Scenario: Late independent result

- **WHEN** a destination lookup completes after a disabled policy was accepted
- **THEN** publication combines that destination with the current disabled policy
- **AND** neither older request snapshots nor timed-out lookup results restore permission

### Requirement: Current-state delivery acquisition

Delivery acquisition SHALL use current validated metadata and return an immutable recording policy with its typed lease. Discovery and construction SHALL remain lazy and bounded. Acquisition SHALL recover from reclaimed pool capacity or idle bindings using current metadata without requiring new metadata revisions.

#### Scenario: Replacement capacity becomes available

- **WHEN** replacement initially fails for lack of pool capacity and retired resources later finish
- **THEN** the next acquisition can use the current destination without another metadata revision

#### Scenario: Selection loses authority

- **WHEN** a selected binding is revoked or replaced before acquisition completes
- **THEN** acquisition omits recording rather than republishing its previous policy

### Requirement: Retiring authority cannot outlive shortened validity

A permitted publication with a shorter validity SHALL shorten affected retiring resources as well as the current resource, including when replacement cannot fit. Refreshing a successor SHALL NOT extend an already retired resource's validity or reactivate a revoked gate.

#### Scenario: Retiring lease outlives successor

- **WHEN** a replacement has a shorter validity than an active retired lease and refresh cannot finish
- **THEN** both resources reject new exports by the shorter deadline
- **AND** observed expiry cancels outstanding operations without waiting for another request

### Requirement: Bounded composed discovery ownership

Discovery eviction SHALL revoke and forget its delivery authority. Background publication SHALL NOT count as request activity. Composed shutdown SHALL stop publication and start bounded pool draining without waiting for non-cooperative resolvers. Retained work SHALL remain accounted until actual completion.

#### Scenario: Idle stack still owns a lease

- **WHEN** the cache evicts a stack after idle retention while a lease remains held
- **THEN** its exports are revoked and publication metadata is removed
- **AND** re-admitting the stack cannot restore the old lease

#### Scenario: Resolver blocks shutdown

- **WHEN** shutdown starts while a resolver ignores cancellation
- **THEN** pools still begin draining and new acquisition is refused
- **AND** shutdown returns within its bound without extending deadlines on repeated calls

### Requirement: Service-authenticated AgentO11y settings discovery

The adapter SHALL read the authorized stack's AgentO11y settings singleton with a service token scoped to its namespace and the AgentO11y audience. It SHALL use a host-configured signer and verified TLS router and refuse redirects. Enabled settings SHALL match both stack IDs. Each configured signal SHALL require a trusted HTTPS origin, its own ingestion identity, and a versioned write reference from the host. Missing references SHALL omit that signal.

#### Scenario: Enabled settings with host-provided references

- **WHEN** the authorized stack's enabled settings supply matching identities and validated origins
- **THEN** the resolver supplies separate destination and policy snapshots with a common validity deadline
- **AND** only signals with a host-supplied reference can be recorded under the existing service policy and capture profile

#### Scenario: Missing or failed settings reads

- **WHEN** the singleton is explicitly disabled, verified missing, refused, or invalid
- **THEN** the resolver preserves those distinctions and the controller revokes superseded delivery authority
- **AND** transient failures may preserve valid prior observations only until their original expiry

### Requirement: Publication from a paired observation

For a paired source, the cache SHALL deduplicate lookups per authorized stack and publish both components under its existing update lock before releasing waiters. It SHALL retain timeout, expiry and idle eviction behavior. An older, timed-out completion SHALL NOT restore previously superseded authority.

#### Scenario: Settings change while requests share discovery

- **WHEN** concurrent requests or background maintenance trigger a due paired lookup
- **THEN** one lookup supplies destination and policy values for their shared observation
- **AND** the controller applies the pair in acceptance order without an intermediate publication that mixes observations

#### Scenario: Cloud startup composes customer delivery

- **WHEN** the Cloud Gateway starts with a valid dedicated host-supplied write credential, approved OTLP origins, settings read authority, and SDK self-observability disabled
- **THEN** it SHALL compose the discovery adapter and delivery controller at startup
- **AND** recording resource construction SHALL wait for an authorized signal acquisition
- **AND** a background metric publisher MAY independently request fresh discovery for a specific stack with persisted aggregate state

### Requirement: Host-supplied OTLP write credential

On Cloud hosts with customer telemetry configured, the Gateway SHALL take the dedicated write credential from the host-provided plugin environment at startup and supply separate trace and metric references with a startup-scoped version unrelated to the credential contents. Missing or invalid write configuration SHALL leave inference available without customer export. A new instance SHALL use the credential supplied for that process.

#### Scenario: Dedicated credential and verified destination
- **WHEN** an authorized stack has an eligible OTLP signal and a valid write reference
- **THEN** its exporter SHALL authenticate only to the exact approved HTTPS signal URL using the resolved ingestion identity
- **AND** each queued send or retry SHALL pass through the existing export gate

#### Scenario: Restricted observations
- **WHEN** customer observations reach an owned OTLP pipeline
- **THEN** traces SHALL be projected to reviewed metadata and metrics SHALL use only reviewed instruments and closed dimensions
- **AND** operator and caller credentials SHALL NOT supply ingestion authority

### Requirement: Customer recording on shared inference routes

The Gateway SHALL acquire authorized customer signal bindings only for request BYOK and stack catalog selections, using the verified caller on the shared logical model path. The first call after successful cold resolution SHALL be observed. The configured producer SHALL use the generation middleware with an isolated metadata-only client, an independently sampled customer trace and independently authorized model metrics.

#### Scenario: Unary or completed stream
- **WHEN** an eligible customer makes a supported model request
- **THEN** one canonical generation span carries normalized usage and completion state, with a request-scoped conversation ID for generic calls or the derived session ID for attributed calls
- **AND** streaming uses the final reported response usage and releases each lease exactly once after observation, including EOF, cancellation and failure

#### Scenario: Configured accounts on a customer stack
- **WHEN** a unary or streaming call uses configured operator accounts, including on a stack with active customer exporters
- **THEN** the Gateway SHALL skip customer settings lookup and customer signal recording while preserving inference and operator observation

#### Scenario: Isolated execution and delivery
- **WHEN** a customer signal is disabled, unavailable or its exporter fails
- **THEN** inference and operator recording retain their own context, credentials and result
- **AND** no fallback destination receives the signal

#### Scenario: Metadata-only capture
- **WHEN** a native request, response or error includes content, credentials or arbitrary metadata
- **THEN** customer signals contain only the reviewed generation fields and metric dimensions

### Requirement: Stack catalog selection measurements

Customer recording SHALL count one logical invocation per observed stack catalog selection sequence, one attempt per candidate decision and one fallback invocation if a second candidate was reached. Counters SHALL include the bounded routed position and fixed decision class. The generation SHALL identify the selected candidate when available. The recording SHALL use the existing per-stack signal policies, omit provider keys and free-form content, and preserve operator behavior.

#### Scenario: Primary succeeds after a transport retry

- **WHEN** the first candidate retries internally and returns a result
- **THEN** the receiver observes one call, one selected candidate decision at position one, and zero fallback calls

#### Scenario: Fallback succeeds or exhausts its candidates

- **WHEN** the primary fails and a second candidate is tried
- **THEN** each candidate contributes one attempt, the call and fallback counters count the invocation once at the terminal position, and only a selected decision has serving attribution

#### Scenario: Stream setup fails before selection

- **WHEN** the primary adapter returns a retryable setup error before exposing its first stream part and the second candidate supplies a stream
- **THEN** the receiver observes failed at position one, selected at position two, one call, one fallback and serving attribution for position two

#### Scenario: Call canceled before any candidate decision

- **WHEN** cancellation prevents the first candidate from being entered
- **THEN** customer catalog measurements omit the call, attempts and fallback

#### Scenario: Stream fails after selection

- **WHEN** a stream fails after the fallback chain has committed to a candidate
- **THEN** the selected candidate retains serving attribution and the late failure creates no additional candidate or fallback measurement

#### Scenario: Isolation and exclusion

- **WHEN** eligible and disabled stacks send catalog and ordinary requests
- **THEN** each eligible stack receives only its own catalog counters and approved generation fields, ordinary calls omit catalog signals, and operator dimensions retain their existing policy

### Requirement: Customer coding-agent attribution profile

The `metadata-only-v3` customer profile SHALL attribute authorized named-catalog calls only with valid session evidence and a verified typed user or service-account principal. It SHALL preserve request correlation and one generation per logical call, without exporting raw session hints or forwarding attribution headers.

#### Scenario: Stock agent evidence

- **WHEN** catalog Messages receives a valid Claude Code session header or catalog Chat Completions receives a valid OpenCode session header or Pi session-affinity header with the exact Pi marker, or catalog Responses receives a valid singleton `Session-Id` with the exact singleton `X-Grafana-Coding-Agent: codex` marker
- **THEN** customer generations carry a hashed session and closed agent name, with `claude-code/subagent` only for the recognized Claude subagent class
- **AND** missing or invalid session evidence, or competing valid OpenCode and Pi profiles on the same call, leaves a generic call-only generation

#### Scenario: Session isolation

- **WHEN** the same native session hint appears under different typed principals, catalogs or base agents
- **THEN** the conversation IDs differ within a tenant; each is a domain-separated SHA-256 of an unambiguously encoded tuple of typed principal, catalog, base agent and native session ID
- **AND** tenants remain isolated by their customer delivery bindings

#### Scenario: Best-effort owner

- **WHEN** an attributed Cloud service-account generation has a verified numeric subject and matching authenticated stack and UID
- **THEN** a bounded cached read through the existing issuer MAY add `agento11y.user.id` from the exact `coding-agent-<uid>` account name only after validating the returned account ID, UID and org
- **AND** any unavailable or mismatched evidence leaves the owner absent without affecting inference or generation delivery

#### Scenario: Metadata-only generation and measured token totals

- **WHEN** an attributed call finishes, falls back or is canceled
- **THEN** the existing logical generation, candidate metadata and measurement behavior is preserved
- **AND** token histograms may carry only the closed base-agent dimension and constant inclusive token semantics in addition to their existing dimensions
- **AND** no new payload, owner, session, repository or branch labels or operator fields are emitted

### Requirement: Per-call client opt-out of customer model recording

The Gateway SHALL skip both customer model signals before acquiring their export bindings only on authenticated named-catalog inference with a permitting catalog and an exact singleton `X-Grafana-Coding-Agent-Capture: cli` header. It SHALL NOT forward the marker to providers.

#### Scenario: Client chooses CLI capture

- **WHEN** a unary or streaming named-catalog call has the exact singleton `cli` marker and the catalog field is omitted or true
- **THEN** neither customer model signal is recorded
- **AND** inference, operator telemetry, audits and catalog routing counters with existing metric authorization continue without depending on client capture or delivery

#### Scenario: Gateway recording continues

- **WHEN** the catalog field is false, the marker is absent, malformed, duplicated or unsupported, or the request is outside authenticated named-catalog inference
- **THEN** the marker does not suppress Gateway recording
- **AND** `gateway` is accepted with no Gateway action

#### Scenario: Marker supplied as a provider header

- **WHEN** a ProviderWire body includes a call header named `X-Grafana-Coding-Agent-Capture`
- **THEN** the body-carried header neither opts out nor reaches the provider

### Requirement: Shared customer metric aggregation

In shared mode the Gateway SHALL persist bounded cumulative metric aggregates by verified stack and destination outside inference. The Gateway SHALL deduplicate retries of the same producer contribution within the retry window and SHALL NOT expose replica identities as customer labels. Shared metric exports SHALL set only `service.name=grafana-ai-gateway` on the OTLP resource. Direct metric exports SHALL retain the empty resource.

#### Scenario: Customer resource identity

- **WHEN** different replicas send the baseline and subsequent cumulative values
- **THEN** each shared metric resource contains only the fixed service name, without instance, shard or process environment attributes

#### Scenario: Overlapping producers

- **WHEN** two providers contribute counts of 11 and 5 for the same series and one retries after an ambiguous commit
- **THEN** the durable count is 16 after both contributions are confirmed
- **AND** equivalent histogram sums and bucket counts are preserved without a series per producer

### Requirement: Authorized independent metric publication

A background publisher SHALL discover eligible aggregate state independently of recording providers. It SHALL validate current authorization and the matching destination before sending. Only the current owner of a destination's publication shard SHALL start a new publication. Acknowledgment SHALL apply only to the revision sent.

#### Scenario: Last producer exits

- **WHEN** a contribution is committed and every recording provider for that stack has exited
- **THEN** an authorized publisher can deliver the retained contribution without a new inference call

#### Scenario: Ownership changes

- **WHEN** a publisher loses its lease
- **THEN** it ceases starting sends for that shard and another owner may resume from durable state

#### Scenario: Current authority denies delivery

- **WHEN** the current destination differs or the stack no longer permits metrics
- **THEN** the publisher does not send the stored snapshot to either destination
- **AND** a confirmed local revocation discovered by the publisher invalidates affected cached bindings

### Requirement: Failure isolation for metric storage

Failure of shared storage SHALL NOT activate a direct or process-local fallback writer. Inference and independently eligible signals SHALL remain available. A memory store SHALL be limited to single-process use and SHALL NOT grant customer export authority.

#### Scenario: Shared store unavailable

- **WHEN** the configured database cannot be reached
- **THEN** customer metrics cannot bypass coordination and the model request can proceed

### Requirement: Host-specific customer metric defaults

Cloud SHALL default to MySQL. Direct mode SHALL require explicit selection without a DSN or shard setting. Self-hosted stack catalog metrics SHALL require explicit opt-in, default to bounded memory and require explicit MySQL selection for shared deployments. Storage settings SHALL NOT grant authority, relax namespace checks or change operator metrics.

#### Scenario: A Cloud replica loses its DSN

- **WHEN** MySQL is selected or defaulted and the replica starts without its DSN
- **THEN** the replica omits customer metrics and preserves independently configured generation and trace delivery

#### Scenario: Self-hosted metrics are explicitly requested

- **WHEN** a single-process self-hosted operator opts in with valid authority and no storage overrides
- **THEN** eligible stack catalog metrics use bounded memory without enabling customer traces or generations
- **AND** configured-account calls remain outside the customer telemetry pipeline
