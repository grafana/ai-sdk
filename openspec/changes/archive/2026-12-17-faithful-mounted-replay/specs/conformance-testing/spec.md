## ADDED Requirements

### Requirement: Incremental mounted inbound replay

Mounted Chat Completions and Messages streaming exchanges SHALL replay complete SSE events in order, preserving the provider input. Replay SHALL hold the response open after the first event until the official client SDK consumes a stream event. A streaming exchange without that evidence SHALL fail within a bounded deadline. Unary responses SHALL NOT wait for a stream event.

#### Scenario: Incremental tool continuation
- **WHEN** a recorded client-tool case makes multiple streaming exchanges
- **THEN** the SDK receives an event while each corresponding native response is still held open, including each continuation
- **AND** replay still enforces native request matching and rejects extra or stray requests and unconsumed responses

#### Scenario: A client receives no incremental output
- **WHEN** the Gateway or another transport layer buffers the whole response
- **THEN** replay fails the streaming check rather than releasing the remaining events and accepting the final SDK result

### Requirement: Fixture-declared HTTP response metadata

Shared Gateway replay SHALL serve each fixture body's declared HTTP status and replay only recorded content type, retry-after, request identity and rate-limit headers. Existing fixtures without metadata SHALL keep HTTP 200 and the transport's default content type. Replay SHALL NOT rewrite the entity to match the selected status.

#### Scenario: Pre-stream HTTP failure
- **WHEN** a fixture declares a native HTTP error with retry or rate-limit headers
- **THEN** replay returns the declared status, allowlisted headers and original body without waiting for a client stream event

#### Scenario: In-stream failure
- **WHEN** a streaming fixture contains a provider error event
- **THEN** replay sends it in its original order and does not substitute a new HTTP status
