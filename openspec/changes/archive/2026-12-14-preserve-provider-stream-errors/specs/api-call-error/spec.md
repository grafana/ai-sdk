# API call error delta

## MODIFIED Requirements

### Requirement: APICallError is JSON-serializable losslessly

`APICallError` SHALL declare every JSON-serialized field as exported with a JSON tag. The unexported `cause error` field MAY remain for in-process `Unwrap()` support but MUST NOT participate in JSON serialization. `RequestBodyValues` SHALL use `json.RawMessage`, not `any`, for round-trip fidelity. `IsRetryable` SHALL indicate eligibility for a fresh call, not safe established-stream replay.

#### Scenario: Serialized API error field schema
- **WHEN** the exported provider-domain JSON field schema of `APICallError` is inspected
- **THEN** the exported fields and tags SHALL be:
  - `Message string` -- `json:"message"`
  - `StatusCode int` -- `json:"statusCode"`
  - `URL string` -- `json:"url,omitempty"`
  - `RequestBodyValues json.RawMessage` -- `json:"requestBodyValues,omitempty"`
  - `ResponseHeaders map[string][]string` -- `json:"responseHeaders,omitempty"`
  - `ResponseBody string` -- `json:"responseBody,omitempty"`
  - `IsRetryable bool` -- `json:"isRetryable"`
  - `Data json.RawMessage` -- `json:"data,omitempty"`
  - `Stream *StreamErrorDetails` -- `json:"stream,omitempty"`

#### Scenario: Field shape
- **WHEN** the `APICallError` struct is inspected
- **THEN** the listed fields SHALL be exported with the listed JSON tags, and `Message` SHALL be a public field (not an unexported `message`)

#### Scenario: APICallError round-trip preserves IsRetryable
- **WHEN** an `APICallError` with `IsRetryable: true` is marshaled and unmarshaled
- **THEN** the decoded value SHALL have `IsRetryable == true`

#### Scenario: APICallError round-trip preserves StatusCode and Message
- **WHEN** an `APICallError{StatusCode: 429, Message: "rate limit exceeded"}` is marshaled and unmarshaled
- **THEN** the decoded value SHALL have `StatusCode == 429` and `Message == "rate limit exceeded"`

#### Scenario: Cause is not serialized
- **WHEN** an `APICallError` carrying a non-nil `cause` is marshaled to JSON and unmarshaled back
- **THEN** the decoded value's `Unwrap()` SHALL return `nil` while every exported field SHALL be preserved

### Requirement: Anthropic provider wraps API errors

The Anthropic provider SHALL wrap SDK API call failures in `*provider.APICallError`, preserving the SDK error as the in-process cause. Initial HTTP 200 semantic error events detected by preflight SHALL remain setup errors and SHALL use the known Anthropic error mapping when available. Post-handoff failures SHALL use `StreamPart.APICallError`.

#### Scenario: DoGenerate wraps API error
- **WHEN** `DoGenerate` receives a 429 error from the Anthropic API
- **THEN** the returned error SHALL be a `*provider.APICallError` with `StatusCode` 429, `IsRetryable` true, and the original SDK error accessible via `errors.As` on the cause

#### Scenario: DoGenerate populates Data with structured type
- **WHEN** `DoGenerate` receives an Anthropic error whose body carries `error.type`
- **THEN** `APICallError.Data` SHALL retain the structured error including that type

#### Scenario: DoGenerate wraps 400 error
- **WHEN** `DoGenerate` receives a 400 error from the Anthropic API
- **THEN** the returned error SHALL be a non-retryable `*provider.APICallError` with `StatusCode` 400

#### Scenario: Initial HTTP 200 overloaded stream error is promoted
- **WHEN** the first semantic SSE event is an `overloaded_error` encountered before handoff
- **THEN** `DoStream` SHALL return a synchronous `*provider.APICallError` with status 529 and retryability true
- **AND** its message, inner provider error body, request URL, and structured evidence SHALL be retained

#### Scenario: Malformed first semantic SSE event fails setup
- **WHEN** Anthropic preflight rejects an invalid first semantic event
- **THEN** it SHALL return a setup error, not a provider event with inferred provider metadata

#### Scenario: Initial HTTP 200 API error is promoted and retryable
- **WHEN** the first semantic SSE event is an `api_error` encountered before handoff
- **THEN** `DoStream` SHALL return a synchronous `*provider.APICallError` with status 500 and retryability true

#### Scenario: Other initial HTTP 200 stream errors are not retryable by type
- **WHEN** preflight receives an initial known non-transient or unclassified error
- **THEN** the setup error SHALL carry the mapped status or default 500, with retryability false

#### Scenario: Initial rate limit uses the known mapping
- **WHEN** preflight receives an initial `rate_limit_error`
- **THEN** the setup error SHALL carry status 429 and retryability true

#### Scenario: Post-output transient stream error remains a stream part
- **WHEN** established stream output is followed by an `api_error`, `overloaded_error`, or `rate_limit_error` without explicit overrides
- **THEN** `PartError` SHALL carry provider stream details, the corresponding status 500, 529, or 429, and retryability true, regardless of the HTTP success status

#### Scenario: Post-output unclassified stream error remains non-retryable
- **WHEN** an established stream emits a provider error for which neither explicit metadata nor a known mapping or exact-message rule supplies a status or retryability
- **THEN** `PartError` SHALL retain its provider details, with unset status and retryability false

#### Scenario: Non-200 Anthropic API error retains status inference
- **WHEN** Anthropic returns a non-200 API error with a structured provider error type
- **THEN** the wrapped error SHALL retain the actual HTTP status and existing HTTP retryability inference

#### Scenario: Non-API errors before stream establishment pass through unwrapped
- **WHEN** `DoGenerate` or `DoStream` fails before handoff with a non-API error
- **THEN** it SHALL return the original error without normalizing it as a provider event

#### Scenario: Non-API errors after stream establishment satisfy the PartError contract
- **WHEN** an established Anthropic stream encounters a local parser or transport error
- **THEN** `PartError` SHALL carry a non-nil error with its local origin and process-local cause, not a fabricated provider type or code

## REMOVED Requirements

### Requirement: Anthropic initial semantic event errors
**Reason**: Consolidated into Anthropic provider wraps API errors; the old default masked known statuses other than 529.
**Migration**: Continue classifying errors returned before handoff as setup failures; inspect their mapped status and retryability rather than assuming 500.

### Requirement: Anthropic streamed error retry classification
**Reason**: Consolidated into Anthropic provider wraps API errors; a typed `rate_limit_error` defaults to retryable in the provider mapping.
**Migration**: Read the reported retryability as eligibility for a fresh call, never as authorization for stream replay.

## ADDED Requirements

### Requirement: Established stream error origin and provider evidence

`APICallError.Stream` SHALL distinguish provider events, local decoding or validation failures, and stream transport failures. For an accepted provider error it SHALL preserve message, optional provider type and string or numeric code, meaningful status, retryability, and approved raw evidence. These normalized details SHALL NOT override existing setup classification or Gateway projections.

#### Scenario: Structured provider event with explicit metadata
- **WHEN** an established stream emits an Anthropic-compatible error with `type`, a numeric `code`, a provider `data` value, and explicit status and retryability
- **THEN** the SDK SHALL retain those fields, honor explicit retryability even when false, and NOT replace the code with the status
- **AND** provider-domain JSON round-trip SHALL preserve the code as a number and distinguish absent metadata from present values
- **AND** the stream-specific status and selected payload SHALL NOT overwrite the API call's existing classification or evidence fields

#### Scenario: Payload is malformed or already typed
- **WHEN** an event fails decoding or validation, or an already-typed error reaches orchestration
- **THEN** no message-based provider classification SHALL be applied to that error
- **AND** a local failure SHALL retain its available cause, while an already-typed provider part SHALL be delivered without replacing its error value

#### Scenario: Initial HTTP failure
- **WHEN** a provider rejects the initial request with HTTP 429
- **THEN** the setup error SHALL carry the actual HTTP status and existing retry classification and SHALL NOT be an established-stream event

### Requirement: Error evidence does not cross public projections implicitly

Provider-domain evidence SHALL NOT be copied into UI or Gateway errors by default. Each boundary SHALL project only its existing fields under its existing authorization and sanitization rules; internal evidence SHALL NOT bypass credential protection or tenant isolation.

#### Scenario: Provider error contains a credential canary
- **WHEN** an error embeds a known credential in a raw field or provider detail
- **THEN** the default UI and Gateway responses SHALL NOT disclose the credential or serialize provider-domain error details wholesale
- **AND** authorized diagnostics SHALL retain permitted native fields after applying the owning redaction policy

#### Scenario: SDK metadata does not implicitly reclassify a Gateway error
- **WHEN** the SDK infers status from a compatible error code or retains Anthropic's explicit scalar evidence
- **THEN** Gateway public classification and authorized native summaries SHALL remain governed by their existing contracts, not by incidental changes in the provider error object
