## ADDED Requirements

### Requirement: Payload-free provider ping

A streaming model SHALL be able to emit a `ping` part as a transient keep-alive, distinct from raw capture and model output.

#### Scenario: Encode a provider ping

- **WHEN** a provider emits a ping
- **THEN** its V4 JSON representation SHALL be `{"type":"ping"}`
