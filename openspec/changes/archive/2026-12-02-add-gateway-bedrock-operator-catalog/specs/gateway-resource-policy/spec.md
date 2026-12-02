# Spec Delta

## MODIFIED Requirements

### Requirement: Outbound model transport bounds

All configured and BYOK model candidates SHALL use one shared HTTP client. It SHALL reject redirects, wait at most 10 seconds for response headers, and limit each decoded body to 16 MiB. The limit SHALL exempt only `text/event-stream` for non-Bedrock providers, or 2xx Bedrock ConverseStream responses with parsed AWS event-stream media type. No bound SHALL be an operator setting.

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

#### Scenario: Unparsable media type
- **WHEN** a response's media type cannot be parsed
- **THEN** the 16 MiB total bound SHALL apply

#### Scenario: Bedrock stream is incremental with bounded frames
- **WHEN** the Gateway sends a native ConverseStream request and receives a 2xx response with media type `application/vnd.amazon.eventstream`
- **THEN** the body SHALL be decoded incrementally, with a 16 MiB native frame limit and existing integrity, request deadline, stream idle and cancellation handling
- **AND** a sequence of valid frames SHALL NOT fail merely because the total decoded body exceeds 16 MiB

#### Scenario: Bedrock media type cannot bypass a non-streaming bound
- **WHEN** a Bedrock unary response or a non-2xx ConverseStream response claims `application/vnd.amazon.eventstream` or `text/event-stream`
- **THEN** the decoded body limit SHALL still apply
- **AND** a successful non-event-stream response from the streaming operation SHALL NOT be treated as an accepted binary stream

#### Scenario: Bedrock request replay stays with Gateway fallback policy
- **WHEN** a Bedrock connection fails, the upstream closes before responding, or upstream returns a redirect
- **THEN** the outbound transport SHALL NOT retry or redirect the signed inference request
- **AND** only existing Gateway attempt policy SHALL determine whether a later configured candidate can run

#### Scenario: Bedrock inference connections can be reused
- **WHEN** successive valid Bedrock calls use the same authority, including from different configured instances
- **THEN** they SHALL be able to reuse connections within the shared pool and its fixed bounds
- **AND** a disconnect after receiving a signed request on a reused connection SHALL NOT cause a second outbound delivery by the transport
