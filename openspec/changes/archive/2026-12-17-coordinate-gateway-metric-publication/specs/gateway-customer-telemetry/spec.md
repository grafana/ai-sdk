## MODIFIED Requirements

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

## ADDED Requirements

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
