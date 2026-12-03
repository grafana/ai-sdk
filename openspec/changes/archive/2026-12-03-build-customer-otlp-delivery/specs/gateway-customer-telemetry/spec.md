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
