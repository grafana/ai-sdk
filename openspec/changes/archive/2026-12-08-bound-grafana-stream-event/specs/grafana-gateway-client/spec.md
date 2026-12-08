# Spec Delta

## MODIFIED Requirements

### Requirement: Server-owned resource bounds and buffered-read backstop

The client SHALL expose no configurable response-processing limits. The Gateway SHALL own resource bounds, and callers SHALL bound work through their `http.Client` and call context. Every buffered read SHALL share one fixed 2 GiB backstop. This covers unary success, non-2xx error bodies including stream setup failures, and discovery. Exceeding the backstop SHALL fail without truncation. This is a parity-preserving match of the registered upstream download limit.

#### Scenario: Limit configuration is absent
- **WHEN** exported declarations and constructor configuration fields are enumerated
- **THEN** no limit type, default-limit function or per-config limit field SHALL exist

#### Scenario: Buffered body crosses the backstop
- **WHEN** a unary, error or discovery body is exactly at the backstop or one byte above it
- **THEN** the body at the backstop SHALL be accepted, and the body above it SHALL fail with a non-retryable bounded protocol error that returns no partial or truncated result

#### Scenario: Declared length crosses the backstop
- **WHEN** a response to a unary, error or discovery read declares a `Content-Length` above the backstop
- **THEN** the client SHALL fail with the same non-retryable bounded protocol error before reading any of the body, and a declared length at or below the backstop, or an unknown length, SHALL be bounded while reading
- **AND** context cancellation or deadline expiry SHALL take precedence over the declared-length failure and remain discoverable with `errors.Is`, with no body read

#### Scenario: Caller bounds a request
- **WHEN** a caller supplies an `http.Client` with its own transport or timeout, or a call context with a deadline
- **THEN** the client SHALL apply those bounds to discovery, unary and streaming calls
- **AND** a context deadline SHALL remain discoverable with `errors.Is` for discovery, unary calls and stream setup, while an established stream SHALL end without a client-generated error

#### Scenario: Guidance describes server-owned bounds
- **WHEN** a reader consults the Grafana provider godoc or the Grafana Gateway guide
- **THEN** it SHALL state that the Gateway owns resource bounds and that callers bound requests through `http.Client` and `context`, with the fixed 2 GiB buffered-read and 64 × 1024 × 1024 UTF-16-unit per-event backstops, without client limit-tuning guidance

### Requirement: Incremental SSE consumption

A successful streaming setup SHALL require SSE media type and return a `StreamResult` whose request body and response headers are client-owned. One goroutine SHALL own the body, parse incrementally with an event backstop but no total-byte or event-count caps, send mapped parts with context-aware backpressure, close the body, and close the output channel exactly once. It SHALL NOT buffer the full response beyond the event being parsed. A body read failure SHALL be a retryable transport error.

#### Scenario: Text stream completes
- **WHEN** the server emits valid start, metadata, sequential text parts, safe errors, and finish frames
- **THEN** the client SHALL deliver every accepted part in order, including required empty deltas and finish, then close the channel

#### Scenario: Consumer is slow
- **WHEN** result delivery blocks and the call context is canceled
- **THEN** the stream owner SHALL stop the blocked send, close the response body, close the channel, and leave no client-owned goroutine reading the stream

#### Scenario: Large stream is accepted
- **WHEN** a stream contains a single event larger than 1 MiB but within the per-event backstop, more than 100,000 events, or more than 64 MiB in total
- **THEN** the client SHALL deliver every part in order and close the channel without a client-generated protocol error

#### Scenario: Stream body read fails
- **WHEN** reading an established stream body fails without context cancellation
- **THEN** the client SHALL emit at most one retryable `PartError` with status 200 that retains the read cause, and close all owned resources

#### Scenario: Unsupported response family is received
- **WHEN** the client receives another unsupported later-package stream part
- **THEN** it SHALL produce an explicit protocol error rather than decoding through provider-domain JSON accidentally

#### Scenario: Hosted dynamic call with preview results
- **WHEN** valid tool input, a provider-owned dynamic call, preliminary results and a final result arrive before finish
- **THEN** all parts and enabled markers SHALL be delivered in order, with false Dynamic/Preliminary pointer presence and input-start dynamic presence retained and final-event-before-EOF behavior unchanged

#### Scenario: Input-start dynamic is presence-sensitive
- **WHEN** otherwise equivalent input-start events omit dynamic or contain false or true
- **THEN** the client SHALL preserve nil, false and true respectively for subsequent core inference

#### Scenario: Deferred result is consumed
- **WHEN** the current request carries an unresolved provider-owned call in history and the response contains only its result and finish
- **THEN** the client SHALL deliver the success or error result without demanding a repeated call or adding a result-level providerExecuted wire member

## ADDED Requirements

### Requirement: Fixed SSE event backstop

The client SHALL bound one event's normalized data at 64 × 1024 × 1024 UTF-16 code units, including separators between data lines and data in an incomplete line. The client SHALL also bound retained event data plus a pending non-data line by the same backstop. Exceeding either bound SHALL terminate with one non-retryable protocol error, before retaining the excess character, without echoing event data. This fixed backstop SHALL expose no configuration.

#### Scenario: Event data is exactly at the backstop
- **WHEN** an event contains exactly the maximum data units, using one or multiple data lines
- **THEN** the client SHALL accept the event independently of transport fragmentation, excluding SSE field prefixes and line terminators from the data count

#### Scenario: Event data crosses the backstop
- **WHEN** data exceeds the maximum by one UTF-16 code unit, including in an unterminated line
- **THEN** the client SHALL emit exactly one non-retryable protocol error and close its body and output channel without delivering that event or later parts

#### Scenario: Unicode units match JavaScript
- **WHEN** data contains BMP or supplementary Unicode characters
- **THEN** the client SHALL count one unit for a BMP character and two for a supplementary character, independent of UTF-8 byte width

#### Scenario: An ignored line grows without termination
- **WHEN** retained event data plus a pending comment or non-data field would exceed the backstop
- **THEN** the client SHALL terminate through the same protocol-error path; completed ignored lines SHALL release their accounting
