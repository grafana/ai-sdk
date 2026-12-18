## MODIFIED Requirements

### Requirement: Stream part JSON follows the V4 shape

Serializing a stream part SHALL emit `warnings` on `stream-start`, as an empty array when there are none, and SHALL encode a response timestamp as UTC with milliseconds, like JavaScript's `Date#toISOString`.

#### Scenario: Stream start without warnings
- **WHEN** a `stream-start` part with no warnings is serialized
- **THEN** the JSON SHALL be `{"type":"stream-start","warnings":[]}`

#### Scenario: Response timestamp
- **WHEN** a `response-metadata` part with a valid nonzero, non-UTC timestamp is serialized
- **THEN** the JSON `timestamp` SHALL be the same instant in UTC with exactly three fractional digits and a `Z` suffix

#### Scenario: Timestamp presence and validation
- **WHEN** a stream part is serialized
- **THEN** a zero timestamp SHALL be omitted without validation; an invalid nonzero timestamp SHALL fail encoding

#### Scenario: Source metadata precedence
- **WHEN** a source stream part is serialized
- **THEN** nonempty metadata on its nested source SHALL replace flat provider metadata without validating the discarded value; otherwise flat provider metadata SHALL be used
- **AND** malformed selected metadata SHALL fail encoding
