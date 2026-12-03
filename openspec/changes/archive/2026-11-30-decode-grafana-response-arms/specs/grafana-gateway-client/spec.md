## ADDED Requirements

### Requirement: Ordinary typed selected-arm response decoding

The Go client SHALL use typed JSON decoding for the fields consumed by the selected content, stream event, warning, source or generated-file arm. Required selected fields, supported capabilities, null and presence rules, and bounded protocol failures SHALL remain effective.

#### Scenario: Inactive variant fields are present
- **WHEN** a supported warning, URL/document source or inline/URL file includes fields used only by another variant
- **THEN** the Go client SHALL preserve the selected fields and ignore the other members even if they carry values of the wrong type for the inactive variant

### Requirement: Bounded error fallback messages

Unknown or malformed error bodies, wrong media types, and transport failures SHALL use local bounded error text rather than copying arbitrary response bytes into the primary message. Context cancellation and deadlines SHALL remain discoverable with `errors.Is`.

#### Scenario: Untrusted error content is not reflected
- **WHEN** a malformed error envelope contains arbitrary response data
- **THEN** the public message SHALL use bounded local text without reflecting untrusted data

## MODIFIED Requirements

### Requirement: Bounded normalized unary consumption

For text/reasoning blocks and tool input/call/result variants, the client SHALL decode only fields consumed by the selected variant and SHALL ignore unrelated variant fields rather than enforce the server's strict output union. Ordinary typed decoding SHALL reject unrepresentable consumed values. Optional null tool flags SHALL normalize to Go absence/zero; explicit false Dynamic and Preliminary values SHALL retain pointer presence.

#### Scenario: Minimal unary success is consumed
- **WHEN** the server returns valid ordered text content, registered finish reason, and valid usage
- **THEN** the client SHALL return those fields plus local request metadata, HTTP response headers/body, and empty warnings when none were supplied

#### Scenario: Server supplies client-owned fields
- **WHEN** a body contains native nested response identity, transport fields and ordered warnings
- **THEN** the client SHALL preserve warnings, ordinary result/content providerMetadata and the raw body while replacing typed request/response with Gateway-hop information
- **AND** typed Response id/modelId/timestamp SHALL remain unset rather than falsely exposing native typed identity

#### Scenario: Unary response exceeds its bound
- **WHEN** the response is one byte larger than the fixed buffered-read backstop or has trailing data
- **THEN** the call SHALL fail without returning a partial or truncated result

#### Scenario: Unary result is outside supported families
- **WHEN** an output discriminator has no supported client mapper
- **THEN** the client SHALL fail explicitly rather than decoding through provider-domain JSON

#### Scenario: Unary warning is malformed
- **WHEN** a warning has an unknown discriminator, a malformed field consumed by its variant or a missing required feature/setting/message
- **THEN** the client SHALL fail through its existing bounded protocol-error path

#### Scenario: Required warning strings are empty
- **WHEN** known variants supply present empty required strings and absent or explicitly empty details
- **THEN** decoding SHALL preserve required values/order and normalize details to empty Go strings

#### Scenario: Provider-owned unary result
- **WHEN** ordered content contains a hosted call and its result
- **THEN** the client SHALL preserve call ownership, IDs, names, input, result and supported markers/metadata without requiring or emitting a result-level providerExecuted wire member

#### Scenario: Unrelated variant fields do not reject valid payloads
- **WHEN** a bounded text, call or result contains unrelated fields, including values not representable by those other variants
- **THEN** the client SHALL decode its relevant payload and ignore the unrelated fields, matching the pinned client at the supported typed projection

#### Scenario: Optional flag normalization
- **WHEN** call/result flags are omitted, null, false or true
- **THEN** null SHALL normalize to absence/zero, false SHALL retain Dynamic/Preliminary pointer presence and true SHALL remain enabled

### Requirement: Closed Gateway error classification

Every non-2xx model or discovery response SHALL be read within the fixed buffered-read backstop and mapped only from the registered public error envelope into the closed categories authentication, forbidden, invalid request, model not found, rate limit, failed dependency, and internal server. The resulting `GatewayError` SHALL expose category, public code, public message, HTTP status, and status-derived retryability and SHALL unwrap to a bounded `*provider.APICallError`.

#### Scenario: Registered error is returned
- **WHEN** the server returns one of the registered error type/status/code documents
- **THEN** `errors.As` SHALL find the matching `GatewayError` category and underlying `*provider.APICallError`, and retryability SHALL match the Gateway version registered in test/conformance/upstream.yaml, independently of nested native retry facts

#### Scenario: Registered error omits or supplies an opaque parameter
- **WHEN** an otherwise valid HTTP or committed SSE error omits `param` or carries any valid JSON value under it
- **THEN** classification, retryability and retention of the HTTP envelope or SSE `error.data` SHALL NOT depend on `param`

#### Scenario: Error is not trusted
- **WHEN** a required error field is missing or null, the status/type/code is unregistered, committed retryability disagrees with the registered status, or an HTTP error body is malformed, oversized or has the wrong media type
- **THEN** the client SHALL report a bounded local non-retryable `*provider.APICallError` without retaining the untrusted message or data

#### Scenario: Transport fails
- **WHEN** HTTP transport fails without context cancellation
- **THEN** the client SHALL return a retryable `*provider.APICallError` that retains the transport cause

#### Scenario: Stream error event is received
- **WHEN** a valid registered error event appears in SSE
- **THEN** it SHALL become an ordered `PartError` with the equivalent bounded `APICallError`, preserving the Go provider contract without ending later valid parts by itself
- **AND** supplied bounded valid error.data SHALL be retained exactly in APICallError.Data, independently of mapped status/retryability, without manufacturing data when absent
- **AND** APICallError.ResponseBody SHALL remain empty rather than manufacturing an HTTP response document from the SSE event

#### Scenario: All-failed data survives classification
- **WHEN** a valid registered non-2xx envelope contains bounded attributed attempts and heterogeneous native errors
- **THEN** errors.As SHALL expose the existing GatewayError and API-call cause with complete envelope Data, while outer status/code/category and hop retryability remain unchanged

#### Scenario: Consumer middleware inspects stream data
- **WHEN** a consumer wrapper reads an attributed PartError followed by valid text and finish
- **THEN** it SHALL observe the retained data and original event order without enabling operator capture or changing core result/error policy

## REMOVED Requirements

### Requirement: Error fallback messages and standard Go member matching
**Reason**: Canonical responses do not rely on case or duplicate order. The bounded fallback behavior is covered by Bounded error fallback messages.
**Migration**: None.

### Requirement: Opaque error bytes remain unmodified
**Reason**: The requirement was conditioned on noncanonical member casing. Complete bounded error envelope retention and Closed Gateway error classification already cover the retained HTTP document and SSE data.
**Migration**: None.
