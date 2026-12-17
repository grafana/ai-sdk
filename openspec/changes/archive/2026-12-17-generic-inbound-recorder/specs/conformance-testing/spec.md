## ADDED Requirements

### Requirement: Generic inbound recording

One recorder SHALL accept native Chat Completions, Messages and Responses cases for a matching direct provider or a local Gateway and declared backend. L1 provider recording remains separate.

#### Scenario: Admit a bounded run

- **WHEN** an operator selects cases using the installed pinned tools
- **THEN** the recorder screens the declarations and requires one approval of cases, destinations, models, limits and estimated cost before provider I/O
- **AND** preflight and declined approvals send no requests; cases cannot supply credentials, arbitrary endpoints, provider-hosted tools or stored resources

#### Scenario: Capture and publish an approved run

- **WHEN** all approved exchanges, including any declared errors, complete and pass post-capture screening
- **THEN** a fresh bundle contains native request bodies, original response bodies, ordered allowlisted HTTP metadata, SDK observations, and tool and SDK versions
- **AND** later turns use SDK-observed assistant output, thinking signatures, replayable reasoning items and tool call IDs with case-declared local results
- **AND** credentials and Vertex OAuth exchanges are not written, and an incomplete or rejected run publishes nothing
- **AND** Gateway observations alone are not independent replay expectations

### Requirement: Existing mounted inbound replay

Existing Chat and Messages fixtures SHALL retain their authentic inputs separately from independently regenerated offline SDK expectations.

#### Scenario: Verify and compare legacy acquisitions

- **WHEN** the existing fixture and pinned official SDK are replayed directly and through the mounted host
- **THEN** direct replay verifies the native requests and SDK-observed continuations and binds the expectation to the input digests and SDK pin
- **AND** mounted replay independently compares SDK results and translated requests, including credential roles before redaction and Messages compatibility and tool headers
- **AND** equivalent Messages plain-text coalescing must preserve text, order and metadata; missing, stale, extra or uninvoked witnesses fail
- **AND** replay never changes acquisition files, mounted replay never updates expectations, and filtered runs claim only their selected inventory
- **AND** direct provider parity, ProviderWire and standalone Chat checks remain independent

## MODIFIED Requirements

### Requirement: Fixture-declared HTTP response metadata

Shared Gateway replay SHALL serve each fixture body's declared HTTP status and replay only recorded content type, retry-after, request identity, rate-limit headers and the Bedrock error type. Existing fixtures without metadata SHALL keep HTTP 200 and the transport's default content type. Replay SHALL NOT rewrite the entity to match the selected status.

#### Scenario: Pre-stream HTTP failure
- **WHEN** a fixture declares a native HTTP error with retry or rate-limit headers or a Bedrock error type
- **THEN** replay returns the declared status, allowlisted headers and original body without waiting for a client stream event

#### Scenario: In-stream failure
- **WHEN** a streaming fixture contains a provider error event
- **THEN** replay sends it in its original order and does not substitute a new HTTP status

## REMOVED Requirements

### Requirement: Recorded mounted inbound API conformance

**Reason:** Inbound acquisition no longer uses a Chat-specific profile.
**Migration:** Use Generic inbound recording; existing proof remains under Existing mounted inbound replay.

### Requirement: Official recorded Messages profiles

**Reason:** New Messages cases no longer use the legacy profile recorder.
**Migration:** Use Generic inbound recording; legacy Messages evidence retains its checks in Existing mounted inbound replay.
