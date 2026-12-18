## MODIFIED Requirements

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

### Requirement: Documented limit ownership
The "Limits" section of `ai-gateway/README.md` SHALL list, for operators, each limit a request can meet and whether Grafana or the Gateway sets it. It SHALL describe current behavior only, without internal component names, removed limits or planned work.

#### Scenario: Ledger content
- **WHEN** an operator reads the Limits section
- **THEN** it SHALL list the Gateway's inference request budget, provider attempt bound, non-streamed response size, response-header timeout, redirect rejection, stream idle limit, and the operator and stack catalog limits
- **AND** it SHALL list Grafana's request duration, request size and concurrency, and the container memory limit
- **AND** it SHALL state that a request reaching Grafana's route timeout is recorded as canceled in Gateway logs and metrics, that the Gateway separately records its own budget expiry, and that the termination grace period must exceed the effective request bound
- **AND** it SHALL state that memory per request grows with the request and response size and JSON encoding, that total memory grows with concurrency, and recommend setting `GOMEMLIMIT` to about 85–90% of the container memory limit
