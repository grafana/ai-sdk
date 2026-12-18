## MODIFIED Requirements

### Requirement: Independent bounded gateway attempts

The harness SHALL isolate replay counters, request capture and tool state by distributing each client’s rows round-robin across lanes and binding each listener to its one active fixture. It SHALL bound startup, readiness, execution and teardown, and SHALL NOT terminate unrelated rows on provider setup or scenario failure.

#### Scenario: Concurrent packaged replay
- **WHEN** the full packaged matrix runs with `N` lanes
- **THEN** up to `N` rows SHALL execute concurrently, but a lane SHALL start its next row only after its current row has settled
- **AND** different lanes SHALL retain independent provider destinations and preserve native TLS and Bedrock SigV4 validation
- **AND** results SHALL reconcile against the full fixture/client inventory in its original order

#### Scenario: Reuse isolated replay control
- **WHEN** the runner starts, activates, deactivates or finishes provider replay
- **THEN** it SHALL use authenticated HTTP over reusable host-loopback connections to the sidecar
- **AND** control operations SHALL require a credential unique to the run without publishing a container port or changing the isolated network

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
