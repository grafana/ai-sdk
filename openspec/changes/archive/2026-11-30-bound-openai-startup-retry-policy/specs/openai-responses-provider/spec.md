## MODIFIED Requirements

### Requirement: Error mapping

The provider SHALL translate OpenAI SDK API errors into `provider.APICallError` carrying the message, URL, request body, status code, response headers, raw body, retryability, and parsed structured error data. Setup API errors SHALL return directly; errors while reading a handed-off stream SHALL be emitted as `PartError` carrying an `APICallError`. Construction and conversion SHALL never panic across the API boundary.

#### Scenario: API error in DoGenerate
- **WHEN** the API returns a 400 error body
- **THEN** `DoGenerate` returns a `provider.APICallError` with status 400 and the parsed error data

#### Scenario: API error opening a stream
- **WHEN** the API returns an HTTP error status instead of a stream
- **THEN** `DoStream` returns an `APICallError` without a stream

#### Scenario: API error during streaming
- **WHEN** a classified API error is read after handoff
- **THEN** the stream emits a `PartError` carrying an `APICallError`

## ADDED Requirements

### Requirement: Bounded Responses stream startup and native error eligibility

OpenAI Responses SHALL treat `response.created` as provisional and wait up to 50 ms per startup read after `response.in_progress`, subject to existing buffer limits and cancellation. The adapter SHALL return a classified failure found before handoff as a setup error and emit subsequent failures in the selected stream.

#### Scenario: Equivalent early and delayed failures
- **WHEN** a classified transient error follows `response.in_progress`
- **THEN** an error received within the startup grace SHALL be returned as a setup error, and the same error received after handoff SHALL be emitted as an error part with the same native classification

#### Scenario: Paused accepted stream
- **WHEN** the provider sends `response.in_progress` and pauses without another startup event
- **THEN** the stream SHALL become available without waiting for the first content event, and subsequent parts SHALL be delivered in order

#### Scenario: Exact streamed quota exhaustion
- **WHEN** a classified SSE error has a nonempty message and either an ordinary error envelope has the exact code or error type `insufficient_quota` or a `response.failed` envelope has that exact nested error code
- **THEN** the native error SHALL be non-retryable in both setup and streaming paths without substituting its status, message or structured evidence
- **AND** an ordinary rate limit or prose mentioning quota SHALL NOT by itself trigger the quota override

#### Scenario: Provider-side work before selection
- **WHEN** an eligible error is returned from setup
- **THEN** eligibility SHALL NOT imply the provider did no work or guarantee exactly-once execution
