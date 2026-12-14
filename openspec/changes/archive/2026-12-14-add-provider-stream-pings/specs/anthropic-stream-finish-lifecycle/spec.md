## ADDED Requirements

### Requirement: Typed Anthropic pings are opt-in

The Anthropic adapter SHALL emit a typed ping for a provider ping on streaming calls only when `includePings` is true. This local option SHALL NOT appear in the provider request body and SHALL NOT change unary results.

#### Scenario: Ping with raw capture enabled

- **WHEN** a stream receives a ping with raw capture and typed pings both enabled
- **THEN** it SHALL emit the raw frame immediately before the typed ping

#### Scenario: Options are independent

- **WHEN** only one option is set
- **THEN** only its corresponding part SHALL be emitted
- **AND** with neither option set, neither part SHALL be emitted for the ping

#### Scenario: Hosted Anthropic model uses the canonical option

- **WHEN** a direct or hosted model receives the `anthropic` call option `includePings`
- **THEN** it SHALL honor the same opt-in policy without introducing host-specific option namespaces
