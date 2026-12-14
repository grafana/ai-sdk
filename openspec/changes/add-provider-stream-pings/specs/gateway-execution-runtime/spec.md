## ADDED Requirements

### Requirement: Provider pings stay internal to SDK calls

The Gateway execution runtime SHALL discard typed provider pings before output lifecycle validation and adapter projection. Pings SHALL NOT restart the shared stream idle timeout.

#### Scenario: Provider pings surround a valid response

- **WHEN** a provider emits pings before, within or after valid lifecycle parts
- **THEN** the inbound adapter SHALL receive only the non-ping parts in their original order
- **AND** a closed provider stream SHALL retain its ordinary clean-close decision

#### Scenario: Keep-alives without model parts

- **WHEN** no other part is delivered within the idle interval
- **THEN** the idle wait SHALL expire even if the provider sends pings
