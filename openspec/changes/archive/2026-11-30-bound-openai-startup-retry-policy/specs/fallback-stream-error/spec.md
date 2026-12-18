## MODIFIED Requirements

### Requirement: Decider applied to stream errors
The configured decider SHALL run exactly once for each synchronous setup error, invalid stream result, or premature EOF while the request context is live. It SHALL NOT inspect or decide on a received provider `PartError`. Fallback SHALL invoke a later candidate only when the decider returns true and a later candidate exists.

#### Scenario: Stream error with context length message
- **WHEN** a candidate's first part is `PartError` whose error message contains "context length"
- **THEN** fallback SHALL select that candidate, relay the error part, and SHALL NOT invoke the decider or a later candidate

#### Scenario: Stream error with generic message
- **WHEN** a candidate's first part is `PartError` whose error message is "model not found"
- **THEN** fallback SHALL select that candidate, relay the error part, and SHALL NOT invoke the decider or a later candidate

#### Scenario: Retryable setup API error
- **WHEN** a candidate's `DoStream` returns a retryable `APICallError` before exposing a stream, and it does not match the HTTP 400 context-window veto
- **THEN** the default decider SHALL allow the next configured candidate

#### Scenario: HTTP 400 context-window phrase veto
- **WHEN** a candidate returns a retryable HTTP 400 setup error with a matching context-window phrase in its message or raw error data
- **THEN** the default decider SHALL stop rather than run another candidate, even when the phrase is unrelated to actual overflow
- **AND** a match SHALL NOT imply another candidate has the same context limit

#### Scenario: Non-retryable setup API error
- **WHEN** a candidate's `DoStream` returns a non-retryable `APICallError`
- **THEN** fallback SHALL return the accumulated failure without invoking a later candidate

#### Scenario: Leading retryable PartError
- **WHEN** a candidate stream's first value is `PartError` with `IsRetryable` true
- **THEN** the part SHALL commit that candidate and the decider SHALL not be called
