## ADDED Requirements

### Requirement: Per-call client opt-out of customer model recording

The Gateway SHALL skip both customer model signals before acquiring their export bindings only on authenticated named-catalog inference with a permitting catalog and an exact singleton `X-Grafana-Coding-Agent-Capture: cli` header. It SHALL NOT forward the marker to providers.

#### Scenario: Client chooses CLI capture

- **WHEN** a unary or streaming named-catalog call has the exact singleton `cli` marker and the catalog field is omitted or true
- **THEN** neither customer model signal is recorded
- **AND** inference, operator telemetry, audits and catalog routing counters with existing metric authorization continue without depending on client capture or delivery

#### Scenario: Gateway recording continues

- **WHEN** the catalog field is false, the marker is absent, malformed, duplicated or unsupported, or the request is outside authenticated named-catalog inference
- **THEN** the marker does not suppress Gateway recording
- **AND** `gateway` is accepted with no Gateway action

#### Scenario: Marker supplied as a provider header

- **WHEN** a ProviderWire body includes a call header named `X-Grafana-Coding-Agent-Capture`
- **THEN** the body-carried header neither opts out nor reaches the provider
