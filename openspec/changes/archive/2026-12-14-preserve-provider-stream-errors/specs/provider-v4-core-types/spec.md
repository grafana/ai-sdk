# Provider V4 core types delta

## ADDED Requirements

### Requirement: Provider stream disposition identifies explicit failure evidence

Provider-domain `StreamPart` SHALL carry an optional typed `Disposition` under JSON `disposition`. `fatal-stream-failure` SHALL occur only on an error part; `native-failed-finish` SHALL occur only on a finish part. Absence SHALL make no assertion. The disposition SHALL remain separate from origin, retryability, and mapped finish reason. UI and Gateway public transports SHALL NOT expose a new disposition field.

#### Scenario: Provider reports a fatal local processing or read failure
- **WHEN** a producer cannot continue processing its input after handoff
- **THEN** it SHALL attach `fatal-stream-failure` to its error part and retain the available cause
- **AND** later cleanup parts SHALL NOT invalidate the evidence of failure

#### Scenario: Native failing finish has a successful-looking projected reason
- **WHEN** a recognized native failed completion projects a reason such as `length`
- **THEN** the finish SHALL carry `native-failed-finish` without rewriting its reason or usage
- **AND** the finish alone SHALL NOT invent an error event

#### Scenario: Ordinary error event
- **WHEN** a producer reports a provider error event or an isolated recoverable decoding error
- **THEN** the event SHALL have no fatal disposition regardless of retryability or origin

#### Scenario: SDK-domain forwarding and serialization
- **WHEN** a provider part crosses a pass-through wrapper or SDK-domain JSON round-trip
- **THEN** a present disposition SHALL survive the round-trip without changing the part discriminator
- **AND** SDK-domain JSON serialization and decoding SHALL reject an invalid disposition or a marker on the wrong part type
