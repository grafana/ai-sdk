# api-call-error Specification

## Purpose

Define structured API-call errors that support retry decisions, in-process cause inspection, and lossless JSON serialization and reconstruction.

## Requirements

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

### Requirement: APICallError type definition

The `provider` package SHALL export an `APICallError` struct that implements the `error` interface. The struct SHALL contain the exported fields listed in the JSON-serializable requirement with JSON tags. The struct MAY retain an unexported `cause error` field for in-process `Unwrap()` support. The struct SHALL expose `Error()` and `Unwrap()` methods.

#### Scenario: APICallError implements error interface
- **WHEN** an `*APICallError` value is assigned to a variable of type `error`
- **THEN** the assignment SHALL compile successfully

#### Scenario: Error() includes status code and message
- **WHEN** `Error()` is called on an `APICallError` with `StatusCode` 429 and `Message` "rate limit exceeded"
- **THEN** the returned string SHALL contain both "429" and "rate limit exceeded"

#### Scenario: Unwrap returns the cause in process
- **WHEN** `Unwrap()` is called on an `APICallError` constructed with a non-nil cause
- **THEN** the returned error SHALL be the original cause error (only valid in the originating process and not preserved by JSON serialization)

### Requirement: NewAPICallError accepts json.RawMessage RequestBodyValues

`APICallErrorOptions.RequestBodyValues` SHALL be typed as `json.RawMessage` (not `any`). Callers that previously passed a typed value SHALL marshal it via `json.Marshal` before construction, or the `NewAPICallError` constructor SHALL accept the typed value via a sibling helper that internally marshals.

#### Scenario: Typed RequestBodyValues passed to constructor
- **WHEN** a caller has typed request data and calls a constructor that accepts a typed value
- **THEN** the resulting `APICallError.RequestBodyValues` SHALL be the JSON encoding of the typed value as `json.RawMessage`

### Requirement: Default retryability from status code

The `NewAPICallError` constructor SHALL auto-compute `IsRetryable` from the status code when the caller does not explicitly set it. Status codes 408, 409, 429, and >= 500 SHALL default to retryable. All other status codes SHALL default to non-retryable. An `APICallError` reconstructed from JSON carries its serialized `IsRetryable` field and does not invoke constructor defaulting.

#### Scenario: 429 defaults to retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 429 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: 500 defaults to retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 500 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: 503 defaults to retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 503 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: 408 defaults to retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 408 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: 409 defaults to retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 409 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: 400 defaults to non-retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 400 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `false`

#### Scenario: 401 defaults to non-retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 401 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `false`

#### Scenario: 403 defaults to non-retryable
- **WHEN** `NewAPICallError` is called with `StatusCode` 403 and no explicit `IsRetryable`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `false`

#### Scenario: Explicit IsRetryable overrides default
- **WHEN** `NewAPICallError` is called with `StatusCode` 400 and `IsRetryable` explicitly set to `true`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `true`

#### Scenario: Explicit non-retryable overrides default for 500
- **WHEN** `NewAPICallError` is called with `StatusCode` 500 and `IsRetryable` explicitly set to `false`
- **THEN** the resulting error SHALL have `IsRetryable` equal to `false`

### Requirement: Retryability is distinct from stream replay safety

`APICallError.IsRetryable` SHALL indicate that the provider failure is eligible
for a fresh API call. It SHALL NOT imply that replaying an established stream is
safe. Any consumer that retries after receiving stream parts MUST separately
establish that no output or effects escaped the failed attempt.

#### Scenario: Retryable error follows partial output
- **WHEN** an established provider stream emits output and later emits an `APICallError` with `IsRetryable` true
- **THEN** the error SHALL remain eligible for a caller-controlled fresh call
- **AND** `IsRetryable` alone SHALL NOT authorize transparent replay of the established stream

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

### Requirement: Anthropic structured error payload

The anthropic provider SHALL populate `APICallError.Data` with the parsed error envelope, at minimum provider error `type` and `message`, mirroring upstream `createJsonErrorResponseHandler` and `APICallError.data`. Gateway error-category normalization SHALL remain outside this provider. If parsing fails, `Data` MAY be empty and the raw body SHALL remain in `ResponseBody`.

#### Scenario: Anthropic structured error payload
- **WHEN** an Anthropic API error body cannot be parsed
- **THEN** `Data` MAY be empty but `ResponseBody` SHALL retain the raw body

### Requirement: Fallback decider uses structured error inspection

The fallback decider SHALL use `errors.As` to extract `*provider.APICallError` and inspect `IsRetryable` to decide whether to try the next model. Unknown errors SHALL default to trying the next candidate. JSON-reconstructed errors with nil cause MUST remain fully usable because `IsRetryable` is a first-class JSON field. This provider-domain invariant SHALL NOT define an HTTP transport contract.

#### Scenario: Retryable API error triggers fallback
- **WHEN** the current model returns a `*provider.APICallError` with `IsRetryable` true, whether constructed directly or reconstructed through provider-domain JSON
- **THEN** the decider SHALL return `true`

#### Scenario: Non-retryable API error stops fallback
- **WHEN** the current model returns a `*provider.APICallError` with `IsRetryable` false
- **THEN** the decider SHALL return `false`

#### Scenario: Unknown error triggers fallback
- **WHEN** the current model returns an error that is not a `*provider.APICallError`
- **THEN** the decider SHALL return `true`

#### Scenario: JSON-reconstructed APICallError works in decider
- **WHEN** an `APICallError` is marshaled and unmarshaled with `encoding/json`
- **THEN** the fallback decider SHALL successfully extract it via `errors.As` and inspect `IsRetryable`
- **AND** this SHALL establish only a provider-domain representation invariant, not an HTTP transport contract

#### Scenario: Context-window error stops fallback
- **WHEN** the current model returns a `*provider.APICallError` with `StatusCode` 400 whose `Data`/`Message` indicates a context-length/context-window failure
- **THEN** the decider SHALL return `false`

### Requirement: Fallback context-length exception

The decider SHALL NOT fail over on context-window/context-length failures because the next candidate would fail identically. Detection SHALL be a localized decider predicate: `*provider.APICallError` with `StatusCode == 400` and a context-length signal in `Data`/`Message`. This heuristic SHALL NOT introduce a public context-window error category; upstream has none.

#### Scenario: Fallback context-length exception
- **WHEN** a status-400 API-call error signals context length in `Data` or `Message`
- **THEN** the localized decider predicate SHALL stop fallback without adding a public error category

### Requirement: Unsupported functionality sentinel
The provider package SHALL export a sentinel error for deterministic adapter rejection of a registered feature before any provider I/O. Adapters SHALL wrap it with context. It SHALL be distinct from APICallError and SHALL NOT carry an HTTP status or retryability.

#### Scenario: Core retry does not repeat a rejection
- **WHEN** StreamText or GenerateText receives a wrapped unsupported-functionality error from a model call
- **THEN** the call SHALL fail after one attempt without retry delay

#### Scenario: Wrapped identity survives
- **WHEN** an adapter returns the sentinel wrapped with contextual messages
- **THEN** errors.Is SHALL identify the sentinel and errors.As SHALL NOT find an APICallError

### Requirement: Default fallback advances past unsupported functionality
The default fallback decider SHALL treat a wrapped unsupported-functionality error as an eligible pre-commit failure and try the next candidate. A configured decider SHALL remain authoritative. Exhausted attempts SHALL keep every sentinel identity in the returned error.

#### Scenario: Next candidate serves the request
- **WHEN** the first candidate rejects with the sentinel and the second succeeds, in unary or streaming setup
- **THEN** the default decider SHALL advance once and return the second candidate's result

#### Scenario: All candidates reject
- **WHEN** every candidate rejects with the sentinel
- **THEN** the returned error SHALL satisfy errors.Is for the sentinel and each candidate SHALL have been invoked once

#### Scenario: Custom decider stops
- **WHEN** a configured decider returns false for the sentinel
- **THEN** no later candidate SHALL be invoked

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
