## ADDED Requirements

### Requirement: Mounted Responses failure and interruption evidence
Credential-free Gateway conformance SHALL test the mounted namespace `POST /v1/responses` route through the registered official OpenAI Go and Node clients. It SHALL distinguish the HTTP response, wire events and SDK interpretation. The required Responses invocation SHALL reuse its tagged build for an isolated terminal test host and require separate terminal evidence, without changing the recorded-success inventory.

#### Scenario: An imported early error is not a mounted failed event
- **WHEN** the registered upstream quota tape is replayed directly and through the mounted route
- **THEN** direct wire evidence SHALL retain the native failure sequence, with SDK errors reported separately
- **AND** the Gateway SHALL respond with a redacted HTTP rate-limit error before starting SSE

#### Scenario: An active stream fails
- **WHEN** a synthetic backend fails after emitting output with a live caller
- **THEN** the mounted stream SHALL emit exactly one redacted `response.failed` after that output and SHALL NOT report completion or an incomplete result
- **AND** a control that omits the native failure SHALL NOT produce the explicit native error's mapped category

#### Scenario: Transport interrupts the stream
- **WHEN** a transport is truncated, a mounted caller aborts after receiving output, or the test host route deadline expires during a mounted response
- **THEN** the test SHALL distinguish that interruption from a provider terminal
- **AND** canceled or expired mounted streams SHALL NOT synthesize a terminal event or retry the provider request

#### Scenario: Incomplete outcomes
- **WHEN** a synthetic backend reports a length or content-filter finish
- **THEN** the mounted clients and wire SHALL observe exactly one incomplete terminal with the correct reason, output and usage
- **AND** an explicit replay of the length-limited native acquisition SHALL require its validated original SSE and provenance; missing evidence SHALL fail, not pass or skip
