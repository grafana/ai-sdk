## ADDED Requirements

### Requirement: Catalog control of client observability opt-out

The `ModelCatalog` resource SHALL accept the optional boolean `spec.allowClientObservabilityOptOut` under its ordinary read and write permissions. When omitted, its effective value SHALL be true. The catalog editor SHALL show the effective value in a single switch editable only by catalog writers.

#### Scenario: Existing catalog without the field

- **WHEN** a reader opens a catalog that does not set the field
- **THEN** the catalog allows client observability opt-out and the editor displays an enabled setting

#### Scenario: Writer requires Gateway recording

- **WHEN** a catalog writer turns the setting off
- **THEN** the editor saves explicit false to the existing resource
- **AND** reads and subsequent catalog edits preserve false until a writer changes it
