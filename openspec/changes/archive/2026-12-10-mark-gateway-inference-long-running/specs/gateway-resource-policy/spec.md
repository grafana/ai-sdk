## MODIFIED Requirements

### Requirement: Documented limit ownership
The "Limits" section of `ai-gateway/README.md` SHALL list, for operators, each limit a request can meet and whether Grafana or the Gateway sets it. It SHALL describe current behavior only, without internal component names, removed limits or planned work.

#### Scenario: Ledger content
- **WHEN** an operator reads the Limits section
- **THEN** it SHALL list the Gateway's inference request budget, provider attempt bound, non-streamed response size, response-header timeout, redirect rejection, stream idle limit, and the operator and stack catalog limits
- **AND** it SHALL list Grafana's 60-second route timeout, request size and concurrency, and the container memory limit
- **AND** it SHALL explain that marked inference operations bypass ordinary in-flight request filters on Grafana 13.4 or later where those filters are enabled
- **AND** it SHALL distinguish Grafana 13.4 or later, which omits the route timeout on marked inference operations, from older supported versions, which retain it for both unary and streaming requests
- **AND** it SHALL explain that the Gateway's absolute inference budget still applies even without a host deadline
- **AND** it SHALL state that the Gateway counts and logs its own budget expiry separately from incoming cancellation, that Grafana's route timeout can arrive as cancellation, that the plugin counts cancellations but filters out their Debug records, and that the termination grace period must exceed the effective request bound
- **AND** it SHALL state that memory per request grows with the request and response size and JSON encoding, that total memory grows with concurrency, and recommend setting `GOMEMLIMIT` to about 85–90% of the container memory limit
