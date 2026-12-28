## ADDED Requirements

### Requirement: Retry of pre-output stream errors
`StreamText` SHALL retry a `PartError` whose `APICallError.IsRetryable` is true when the attempt has emitted nothing but stream start, response metadata and raw parts. Request and stream retries SHALL share one per-step budget, so a step makes at most `MaxRetries + 1` model calls, and backoff SHALL continue across both. A discarded attempt SHALL NOT contribute step content, usage, error callbacks or UI chunks other than raw parts already forwarded. A tool choice violation SHALL NOT be retried.

#### Scenario: Error before output
- **WHEN** the first attempt emits a retryable error before any output and the second succeeds
- **THEN** the result SHALL contain only the second attempt and `OnError` SHALL NOT be called

#### Scenario: Budget exhausted
- **WHEN** every attempt fails before output with a retryable stream error
- **THEN** the last error SHALL be reported once after `MaxRetries + 1` model calls

#### Scenario: Retry delay headers
- **WHEN** the failing attempt carries `retry-after-ms` or `retry-after`
- **THEN** the delay SHALL follow the rate-limit header rules

#### Scenario: Canceled during delay
- **WHEN** the context is canceled while waiting to retry
- **THEN** the run SHALL abort without another model call

## MODIFIED Requirements

### Requirement: MaxRetries option
The system SHALL accept a `MaxRetries` option on both `StreamText` and `GenerateText` that controls how many retry attempts are made after the initial call fails. The default value SHALL be 2 (up to 3 total attempts). A value of 0 SHALL disable retry entirely. A negative value SHALL fail the call before the model is invoked.

#### Scenario: Default retry behavior
- **WHEN** `StreamText` is called without specifying `MaxRetries`
- **THEN** the system SHALL retry retryable errors up to 2 times (3 total attempts)

#### Scenario: Retry disabled
- **WHEN** `MaxRetries` is set to 0
- **THEN** the system SHALL NOT retry any errors and SHALL return the original error unwrapped

#### Scenario: Custom retry count
- **WHEN** `MaxRetries` is set to 5
- **THEN** the system SHALL retry retryable errors up to 5 times (6 total attempts)

#### Scenario: Negative retry count
- **WHEN** `MaxRetries` is negative
- **THEN** the call SHALL fail without invoking the model

### Requirement: Retryable error classification
The system SHALL only retry errors that are `*provider.APICallError` with `IsRetryable` set to `true`. Errors that are not `APICallError` or have `IsRetryable` set to `false` SHALL NOT be retried.

#### Scenario: Retryable error triggers retry
- **WHEN** `DoStream` returns a `*provider.APICallError` with `IsRetryable` set to `true`
- **THEN** the system SHALL retry the call after the computed backoff delay

#### Scenario: Non-retryable error stops immediately
- **WHEN** `DoStream` returns an error that is not a `*provider.APICallError`
- **THEN** the system SHALL NOT retry and SHALL return the error

#### Scenario: Retryable false stops immediately
- **WHEN** `DoStream` returns a `*provider.APICallError` with `IsRetryable` set to `false`
- **THEN** the system SHALL NOT retry and SHALL return the error

#### Scenario: Retryable established-stream error is not replayed
- **WHEN** an established provider stream has produced output and then emits a retryable `PartError`
- **THEN** `StreamText` SHALL surface the stream error without invoking `DoStream` again
