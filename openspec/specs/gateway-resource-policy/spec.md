# gateway-resource-policy Specification

## Purpose
Assign every Gateway resource limit to one owner (the plugin host for request size, the incoming route deadline, concurrency and memory; the Gateway for the inference budget, provider attempts, the outbound model transport and stream idle and drain time), so that API adapters own no size accounting and never reject, omit or truncate output because of its size.

## Requirements

### Requirement: Outbound model transport bounds

All configured and BYOK model candidates SHALL use one shared HTTP client. It SHALL reject redirects and limit each decoded body to 16 MiB. The limit SHALL exempt only `text/event-stream` responses with status below 400 for non-Bedrock providers, 2xx Bedrock ConverseStream responses with parsed AWS event-stream media type, or 2xx Bedrock Mantle streaming Responses with parsed `text/event-stream` media type. No bound SHALL be an operator setting.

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
- **WHEN** a non-Bedrock `text/event-stream` response with status below 400, plain or compressed and with any media-type parameters or case, totals more than 16 MiB, or carries one event above 16 MiB
- **THEN** the transport SHALL read it to its end without a response-too-large error, subject to the execution time bounds

#### Scenario: HTTP error labeled as an event stream
- **WHEN** a response with status 400 or above claims `text/event-stream`
- **THEN** the 16 MiB total bound SHALL apply and a failed body read SHALL drive fallback classification as it does for any other media type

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

### Requirement: Execution time bounds
Production inference operations SHALL use one absolute execution deadline, the earlier of the incoming deadline and `inference_request_budget` elapsed time. The shared runtime SHALL start the budget before model selection, without resetting it at any attempt. Established streams SHALL retain the 30-second idle limit between represented parts and one post-terminal drain bounded by one second, not by a part count.

#### Scenario: Request deadline ends the call
- **WHEN** the effective execution deadline expires during selection, an attempt or stream consumption
- **THEN** the model context SHALL be canceled, no later attempt SHALL begin, and the handler SHALL write an error before commitment or a terminal event after it, if the writer is still usable
- **AND** its category SHALL follow the execution context's error: timeout for `DeadlineExceeded`, cancellation for `Canceled`; logs and metrics SHALL distinguish Gateway budget expiry from incoming cancellation or deadline expiry

#### Scenario: No platform deadline
- **WHEN** the incoming request has no deadline
- **THEN** the Gateway's budget SHALL bound the inference operation, and caller cancellation SHALL still propagate
- **AND** an Anthropic unary attempt SHALL receive the execution deadline, including for large-token requests that require a context deadline

#### Scenario: Configure the inference request budget
- **WHEN** the serving plugin starts
- **THEN** an unset or empty `inference_request_budget` SHALL default to 4 minutes 30 seconds
- **AND** a configured value SHALL be a positive duration; an invalid value SHALL fail startup without echoing its contents

#### Scenario: Continuously ready provider during drain
- **WHEN** a canceled provider channel stays ready with parts after terminal handling
- **THEN** the drain SHALL stop when the drain duration expires, regardless of how many parts it consumed

#### Scenario: Many provider parts within the deadlines
- **WHEN** a provider emits more than 100,000 valid parts before finish within the request deadline and idle duration
- **THEN** every part SHALL be represented in order and the finish SHALL be written

### Requirement: Adapters own no size accounting
A Gateway API adapter SHALL NOT reject, omit or truncate a request-valid or output-valid value because of its size, cardinality or encoded length. Size SHALL be bounded only by the platform request size, the outbound transport, the execution time bounds and the plugin host.

#### Scenario: Large outputs succeed
- **WHEN** a provider returns any of the following, each valid and within the outbound bound:
  - a unary result whose encoded document exceeds 8 MiB;
  - a stream event whose complete frame exceeds 1 MiB;
  - a start with more warnings than a 1 MiB frame could hold;
  - raw usage above 1,048,576 bytes;
- **THEN** the Gateway SHALL return it complete and successful

#### Scenario: Large failure documents succeed
- **WHEN** an HTTP or SSE failure carries an execution overview and native summaries whose encoded document exceeds 64 KiB
- **THEN** the complete failure document SHALL be written with its overview and summaries

#### Scenario: Validity still fails
- **WHEN** an output of any size contains invalid UTF-8, an unknown discriminator, a non-object metadata namespace, non-object raw usage or an unsafe token count
- **THEN** the existing safe error behavior SHALL apply, without partial output

### Requirement: Single complete encoding
The Gateway SHALL encode each unary result, finish frame and HTTP or SSE error once, as a complete document that already contains its optional execution metadata and native summaries. An error SHALL fall back to its fixed base document only when that encoding fails. JSON SHALL never be truncated, and a primary output that fails validation or encoding SHALL never become a success.

#### Scenario: Enriched error cannot be encoded
- **WHEN** encoding an error document with its optional metadata fails
- **THEN** the fixed base error document with the same status and classification SHALL be written instead

#### Scenario: Primary success cannot be encoded
- **WHEN** a unary result or finish fails validation or encoding
- **THEN** the unary handler SHALL return the fixed internal error before HTTP 200, or the stream SHALL attempt one terminal internal error, and no candidate SHALL be replayed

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

### Requirement: Large-output client evidence
Automated tests SHALL prove that both registered clients (the pinned TypeScript Gateway client and the Go `providers/grafana` client) send large requests and consume large outputs through the real plugin route host. They SHALL NOT add or modify recorded provider fixtures.

#### Scenario: Both clients through the test host
- **WHEN** a fake native provider behind the built plugin returns a unary result above 8 MiB, a stream frame above 1 MiB and raw usage above 1 MiB, each within the outbound bound
- **THEN** both clients SHALL receive the complete values in unary and streaming mode, and no file under `test/conformance/*/recorded/` SHALL change

#### Scenario: Long stream through the test host
- **WHEN** a fake native provider behind the built plugin streams more than 16 MiB in total
- **THEN** both clients SHALL receive the complete stream and its finish

#### Scenario: Large request through the test host
- **WHEN** a client sends a request above 1 MiB with an inline file through the built plugin
- **THEN** the fake native provider SHALL receive the file and the call SHALL succeed

#### Scenario: Oversized request through the test host
- **WHEN** a client sends a request above the plugin's route message size through the built plugin
- **THEN** the request SHALL fail before selection, with zero native calls

### Requirement: Platform-owned request size
The Gateway SHALL NOT apply its own request-body byte bound or offer a request-size setting. The plugin host's route message size SHALL bound each request, body included, before any Gateway code runs. A refused caller's body SHALL NOT be read. Settings named `max_request_bytes` or `max_model_duration` SHALL be ignored, whatever their value.

#### Scenario: Request above the former bound
- **WHEN** an authorized language-model request with an inline file is above 1 MiB and below the host route message size
- **THEN** it SHALL reach mapping and selection and succeed like any other valid request

#### Scenario: Request above the host message size
- **WHEN** a request exceeds the host route message size
- **THEN** the host SHALL reject it in its own error format, with zero selection and zero model calls, and the Gateway SHALL NOT be required to produce a ProviderWire error document

#### Scenario: Refused caller
- **WHEN** access policy refuses a caller on a body-carrying route
- **THEN** the permission document SHALL be written without reading the request body

#### Scenario: Removed settings are ignored
- **WHEN** an operator sets `max_request_bytes` or `max_model_duration`, including to a non-numeric or non-positive value
- **THEN** startup SHALL succeed and the value SHALL have no effect on request size or duration

### Requirement: Shared provider attempt bound
One fixed bound of 8 provider attempts per request SHALL limit operator-catalog chains, stack-catalog chains and BYOK accounts. A catalog model's primary plus fallbacks SHALL be at most 8, checked at operator catalog load and on every stack-catalog request. A BYOK request's selected-provider accounts SHALL be at most 8, checked at decoding. A composed routing chain SHALL be at most 8 candidates, checked before any provider request. The bound SHALL NOT be a setting.

#### Scenario: Configured chain at and above the bound
- **WHEN** a configured model has a primary and 7 fallbacks, or a primary and 8 fallbacks
- **THEN** the first SHALL load and the second SHALL fail configuration loading with the existing secret-safe cardinality error

#### Scenario: BYOK accounts at and above the bound
- **WHEN** the selected provider's BYOK array has 8 accounts, or 9 accounts
- **THEN** the first SHALL be accepted and the second SHALL receive the fixed BYOK credentials 400 with zero native calls

#### Scenario: Unused BYOK provider is not counted
- **WHEN** an unused provider's BYOK array has 9 or more well-formed accounts
- **THEN** the request SHALL be accepted, and those accounts SHALL NOT count toward the bound

#### Scenario: Routed chain at and above the bound
- **WHEN** routing controls compose a chain of 8 candidates, or of 9 candidates
- **THEN** the first SHALL run normally and the second SHALL fail with the fixed routing attempt-bound document, with zero native calls and no truncation

#### Scenario: Stack-catalog chain above the bound
- **WHEN** a stored stack catalog has a model with a primary and 8 fallbacks
- **THEN** a call to any of its models SHALL fail with the catalog configuration category, with zero provider requests

### Requirement: Stack-catalog bounds
Every stack-catalog request SHALL hold the stored catalog to the operator catalog's shape bounds: 1,024 public IDs including aliases, 128 aliases and 8 candidates per model, 320-byte public IDs, and 2,048 bytes per name, description, provider and model value. A call SHALL construct at most 8 provider models and SHALL retain no catalog, built model or key after it ends. Grafana's storage, not a Gateway setting, SHALL bound the stored object's size.

#### Scenario: Catalog above a shape bound
- **WHEN** a stored stack catalog has 1,025 public IDs including aliases
- **THEN** every call against it SHALL fail with the catalog configuration category, with zero provider requests

#### Scenario: No state across requests
- **WHEN** many calls run against many stack catalogs
- **THEN** the Gateway SHALL keep no per-catalog model, key or observer after each call ends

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
