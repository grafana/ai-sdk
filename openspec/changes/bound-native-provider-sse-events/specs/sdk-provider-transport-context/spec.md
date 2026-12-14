# Spec Delta

## ADDED Requirements

### Requirement: Native SSE framing bounds individual events

OpenAI Responses, including Mantle, SHALL limit one SSE event to 512 Mi UTF-16 code units. Anthropic Messages, including Vertex, SHALL use 64 Mi units. The reader SHALL enforce the bound on buffered event data and unfinished lines before JSON decoding, regardless of response Content-Type or raw selection. Crossing the bound SHALL close the response body and emit exactly one non-retryable stream error without emitting the offending event.

#### Scenario: Responses completion repeats large generated images
- **WHEN** a `response.completed` event exceeds 64 MiB of ASCII data but stays within the Responses bound
- **THEN** normal completion processing SHALL deliver its usage and finish without a stream error

#### Scenario: Messages accepts a large event
- **WHEN** an Anthropic event exceeds 32 MiB of ASCII data but stays within the Messages bound
- **THEN** the event SHALL be handled normally, including raw evidence if requested

#### Scenario: Anthropic dispatches named SSE events
- **WHEN** an Anthropic response uses an `event:` field to identify a Messages or error event
- **THEN** the adapter SHALL preserve named dispatch, including named-only frames, and count any retained event name against the event bound

#### Scenario: Oversized event ends the stream
- **WHEN** an event exceeds its provider's limit, including before the first semantic output or across several data lines
- **THEN** the adapter SHALL expose one terminal stream error, with no raw or normalized part from the offending event or a later event
- **AND** the adapter SHALL not wait for the event delimiter before closing an oversized unfinished line

## MODIFIED Requirements

### Requirement: Startup retention is bounded independently of raw selection

Both native adapters SHALL stop preflight once the inspected prefix reaches 64 events or 1 MiB of event payload, using the same threshold with or without raw output. Valid events SHALL NOT fail this threshold. The adapter SHALL hand off the inspected events in order, including the event that reaches or crosses the threshold. Provider failures recognized during preflight SHALL retain setup-error classification; failures read after handoff SHALL surface on the stream.

#### Scenario: Startup prefix exceeds the budget
- **WHEN** pings, ignored events, or other startup frames reach a threshold before normal handoff
- **THEN** DoStream SHALL hand off without waiting for a later event, preserving the buffered evidence and processing subsequent events in order

#### Scenario: First semantic event is larger than the startup budget
- **WHEN** the first valid semantic event exceeds 1 MiB but fits within the provider's individual event bound
- **THEN** startup SHALL hand off the event rather than return a setup error

### Requirement: Transport capture preserves SDK ownership

Adapters SHALL retain SDK construction, transports, authentication, retries and endpoint rewriting. Capture SHALL preserve request bytes and replayability, use the successful attempt's metadata, and propagate failures. Adapters SHALL frame native SSE independently of SDK decoder registrations, close each acquired response body once, and honor cancellation without waiting for consumers to drain.

#### Scenario: Retry returns the successful exchange
- **WHEN** an SDK call retries a transient failure before receiving a successful response
- **THEN** the SDK retains its retry behavior and request replay capability
- **AND** returned headers and request metadata describe the successful exchange without leaking earlier attempt metadata

#### Scenario: Preconfigured OpenAI client remains authoritative
- **WHEN** NewResponsesWithClient receives a provider-owned client, including a Mantle signing client
- **THEN** metadata and raw capture preserve its authentication, endpoint, custom transport, and unchanged signed payload

#### Scenario: Cancellation with a stalled consumer
- **WHEN** a native provider stream consumer stops reading and cancels the context
- **THEN** producer work and cleanup terminate without waiting for new consumer reads
- **AND** the streaming response body is closed exactly once

#### Scenario: Concurrent calls do not share captures
- **WHEN** two calls on the same model execute concurrently with distinct requests and responses
- **THEN** each result and raw stream retains only its own exchange metadata
