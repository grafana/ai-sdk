## MODIFIED Requirements

### Requirement: Host-owned lifecycle and bounded final flush
Draining in-flight requests SHALL belong to the host; the Gateway SHALL NOT depend on receiving a termination signal and SHALL NOT cancel requests on its own when shutdown begins. After the plugin protocol server stops, the Gateway SHALL flush Agent Observability records, attempt records and extension observations, and close extension instances, concurrently under one shared deadline of 1 second, then exit. Records emitted after the flush starts SHALL be dropped and counted, not block or fail.

#### Scenario: Host stops the plugin
- **WHEN** the host stops the plugin process through the plugin protocol, with host tracing unconfigured or its shutdown completing promptly
- **THEN** the Gateway SHALL run its final flush without a termination signal and exit before the host's forced-kill delay

#### Scenario: Final flush exceeds budget
- **WHEN** queued telemetry cannot be delivered within the final-flush budget
- **THEN** the Gateway SHALL abandon it, account for the loss with bounded counters or fixed diagnostics, and exit before the budget ends

#### Scenario: Deployment guidance matches request bounds
- **WHEN** operator documentation describes deployment
- **THEN** it SHALL state that the host's termination grace period must exceed the effective inference request bound plus drain time, and that host tracer shutdown shares the final-flush window

#### Scenario: Extension close shares the budget
- **WHEN** an extension instance's close blocks, fails or panics during the final flush
- **THEN** the Gateway SHALL stop waiting for a blocked close at the shared deadline, count a close that fails or panics, and still flush the other sinks and exit before the budget ends

### Requirement: Host deadline reaches the plugin
A deadline the host sets on a route RPC SHALL reach the Gateway as the deadline of the route request's context, and its expiry SHALL cancel selection and the model call. The Gateway SHALL classify the outcome from the request context's error, which the route RPC reports as a cancellation. The Gateway SHALL keep the incoming route context intact and derive a separate inference execution context bounded by the earlier of the incoming deadline and its own execution budget.

#### Scenario: Route deadline carried into the plugin
- **WHEN** the test host forwards a language-model request with a route deadline
- **THEN** the Gateway's request context SHALL carry a deadline no later than the route deadline

#### Scenario: Route deadline ends a blocked call
- **WHEN** a fake native provider blocks past the route deadline, in unary and streaming mode
- **THEN** the native request SHALL be canceled once the deadline expires, and the plugin SHALL start no further attempt
- **AND** the Gateway SHALL record the outcome as the request context's error reports it, without inferring a timeout from the deadline

#### Scenario: Route without a deadline
- **WHEN** the test host forwards a request without a route deadline
- **THEN** the incoming request context SHALL carry no deadline, the inference execution context SHALL carry the Gateway budget's deadline, and caller cancellation SHALL still cancel the native request
