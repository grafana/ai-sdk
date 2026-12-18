# Spec Delta

## ADDED Requirements

### Requirement: Provider response-header timeout

Streaming inference attempts SHALL wait at most 10 seconds for provider response headers. Unary inference attempts SHALL have no separate response-header timeout and remain subject to the shared execution deadline. The streaming header timeout SHALL NOT be an operator setting.

#### Scenario: Slow unary response headers
- **WHEN** a unary provider attempt returns valid response headers and a complete result after more than 10 seconds but before the effective execution deadline
- **THEN** the Gateway SHALL return the result normally

#### Scenario: Unary response headers outlast the execution deadline
- **WHEN** the execution deadline expires while a unary provider attempt waits for response headers
- **THEN** the existing request deadline handling SHALL apply

#### Scenario: Slow streaming response headers
- **WHEN** a streaming provider attempt waits more than 10 seconds for response headers and the execution context has not ended
- **THEN** the attempt SHALL fail through the existing provider timeout and fallback classification

## MODIFIED Requirements

### Requirement: Outbound model transport bounds

All configured and BYOK model candidates SHALL use one shared HTTP client. It SHALL reject redirects and limit each decoded body to 16 MiB. The limit SHALL exempt only `text/event-stream` for non-Bedrock providers, 2xx Bedrock ConverseStream responses with parsed AWS event-stream media type, or 2xx Bedrock Mantle streaming Responses with parsed `text/event-stream` media type. No bound SHALL be an operator setting.

#### Scenario: Decompressed bytes are counted
- **WHEN** a provider returns a gzip-encoded body under 16 MiB compressed whose decompressed size exceeds 16 MiB
- **THEN** the read SHALL fail with the transport's response-too-large error once the decompressed bytes exceed the bound, unless that response qualifies for its provider's streaming exception

#### Scenario: Each request has its own bound
- **WHEN** two sequential requests through the shared client each return just under 16 MiB
- **THEN** both SHALL succeed, because the bound applies to each response independently and not to the client or the logical call

#### Scenario: Response exceeds the bound
- **WHEN** a provider response not eligible for the stream exception exceeds 16 MiB after decompression
- **THEN** the call SHALL fail through the existing fallback and safe-error classification without returning a partial result

#### Scenario: Stream above the response bound
- **WHEN** a non-Bedrock `text/event-stream` response, plain or compressed and with any media-type parameters or case, totals more than 16 MiB, or carries one event above 16 MiB
- **THEN** the transport SHALL read it to its end without a response-too-large error, subject to the execution time bounds

#### Scenario: Unparsable media type on a response accepted for reading
- **WHEN** a response is accepted for reading but its media type cannot be parsed
- **THEN** the 16 MiB total bound SHALL apply

#### Scenario: Bedrock stream is incremental with bounded frames
- **WHEN** the Gateway sends a native ConverseStream request and receives a 2xx response with media type `application/vnd.amazon.eventstream`
- **THEN** the body SHALL be decoded incrementally, with a 16 MiB native frame limit and existing integrity, request deadline, stream idle and cancellation handling
- **AND** a sequence of valid frames SHALL NOT fail merely because the total decoded body exceeds 16 MiB

#### Scenario: Mantle Responses streaming uses SSE
- **WHEN** a Bedrock Mantle streaming Responses call receives a 2xx response with media type `text/event-stream`
- **THEN** the total body limit SHALL NOT apply, and the stream SHALL remain subject to the execution time bounds

#### Scenario: Bedrock media type cannot bypass a non-streaming bound
- **WHEN** a Bedrock unary response or a non-2xx Bedrock streaming response claims `application/vnd.amazon.eventstream` or `text/event-stream`
- **THEN** the decoded body limit SHALL still apply

#### Scenario: Invalid Bedrock streaming media type
- **WHEN** a 2xx Bedrock streaming response has a missing, malformed, or unexpected media type
- **THEN** the outbound transport SHALL reject the response and close its body without reading it

#### Scenario: Bedrock request replay stays with Gateway fallback policy
- **WHEN** a Bedrock connection fails, the upstream closes before responding, or upstream returns a redirect
- **THEN** the outbound transport SHALL NOT retry or redirect the signed inference request
- **AND** only existing Gateway attempt policy SHALL determine whether a later configured candidate can run

#### Scenario: Bedrock inference connections can be reused
- **WHEN** successive valid Bedrock calls use the same authority, including from different configured instances
- **THEN** they SHALL be able to reuse connections within the shared pool for that invocation mode and its fixed bounds
- **AND** a disconnect after receiving a signed request on a reused connection SHALL NOT cause a second outbound delivery by the transport

### Requirement: Documented limit ownership
The "Limits" section of `ai-gateway/README.md` SHALL list, for operators, each limit a request can meet and whether Grafana or the Gateway sets it. It SHALL describe current behavior only, without internal component names, removed limits or planned work.

#### Scenario: Ledger content
- **WHEN** an operator reads the Limits section
- **THEN** it SHALL list the Gateway's inference request budget, provider attempt bound, non-streamed response size, streaming-only response-header timeout, redirect rejection, stream idle limit, and the operator and stack catalog limits
- **AND** it SHALL list Grafana's 60-second route timeout, request size and concurrency, and the container memory limit
- **AND** it SHALL explain that marked inference operations bypass ordinary in-flight request filters on Grafana 13.4 or later where those filters are enabled
- **AND** it SHALL distinguish Grafana 13.4 or later, which omits the route timeout on marked inference operations, from older supported versions, which retain it for both unary and streaming requests
- **AND** it SHALL explain that the Gateway's absolute inference budget still applies even without a host deadline
- **AND** it SHALL state that the Gateway counts and logs its own budget expiry separately from incoming cancellation, that Grafana's route timeout can arrive as cancellation, that the plugin counts cancellations but filters out their Debug records, and that the termination grace period must exceed the effective request bound
- **AND** it SHALL state that memory per request grows with the request and response size and JSON encoding, that total memory grows with concurrency, and recommend setting `GOMEMLIMIT` to about 85–90% of the container memory limit
