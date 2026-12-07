## MODIFIED Requirements

### Requirement: Publication from a paired observation

For a paired source, the cache SHALL deduplicate lookups per authorized stack and publish both components under its existing update lock before releasing waiters. It SHALL retain timeout, expiry and idle eviction behavior. An older, timed-out completion SHALL NOT restore previously superseded authority.

#### Scenario: Settings change while requests share discovery

- **WHEN** concurrent requests or background maintenance trigger a due paired lookup
- **THEN** one lookup supplies destination and policy values for their shared observation
- **AND** the controller applies the pair in acceptance order without an intermediate publication that mixes observations

#### Scenario: Cloud startup composes customer delivery

- **WHEN** the Cloud Gateway starts with a valid dedicated write credential file, approved OTLP origins, settings read authority, and SDK self-observability disabled
- **THEN** it SHALL compose the discovery adapter and delivery controller at startup
- **AND** discovery and exporter construction SHALL wait for an authorized signal acquisition

## ADDED Requirements

### Requirement: File-backed OTLP delivery

On Cloud hosts with customer telemetry configured, the Gateway SHALL read the dedicated write credential once at startup and supply separate trace and metric references with a startup-scoped version unrelated to the credential contents. Missing or invalid write configuration SHALL leave inference available without customer export. A new instance SHALL load the current file contents.

#### Scenario: Dedicated credential and verified destination
- **WHEN** an authorized stack has an eligible OTLP signal and a valid write reference
- **THEN** its exporter SHALL authenticate only to the exact approved HTTPS signal URL using the resolved ingestion identity
- **AND** each queued send or retry SHALL pass through the existing export gate

#### Scenario: Restricted observations
- **WHEN** customer observations reach an owned OTLP pipeline
- **THEN** traces SHALL be projected to reviewed metadata and metrics SHALL use only reviewed instruments and closed dimensions
- **AND** operator and caller credentials SHALL NOT supply ingestion authority
