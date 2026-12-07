## ADDED Requirements

### Requirement: Customer recording on shared inference routes

The Gateway SHALL acquire authorized customer signal bindings only for request BYOK and stack catalog selections, using the verified caller on the shared logical model path. The first call after successful cold resolution SHALL be observed. The configured producer SHALL use the generation middleware with an isolated metadata-only client, an independently sampled customer trace and independently authorized model metrics.

#### Scenario: Unary or completed stream
- **WHEN** an eligible customer makes a supported model request
- **THEN** one canonical generation span carries request-scoped correlation, normalized usage and completion state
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

## MODIFIED Requirements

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
