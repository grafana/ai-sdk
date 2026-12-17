## ADDED Requirements

### Requirement: Recorded inbound comparison by provider-key ownership

Mounted Chat Completions and Messages conformance SHALL distinguish configured operator and saved customer-key catalogs when checking provider-account fields.

#### Scenario: A saved customer catalog replays a recorded result

- **WHEN** a representative recorded unary or streaming text case runs through a saved customer catalog
- **THEN** the pinned Go and Node client results are compared against direct replay of the same bytes
- **AND** loopback replay verifies the catalog's saved synthetic key, not the operator key
- **AND** a customer-account field cannot be ignored by the operator comparison rules

#### Scenario: A provider field is intentionally withheld or still has a tracked defect

- **WHEN** a result contains a provider-account field or a documented caller-result field
- **THEN** the harness distinguishes a mode-specific intentional difference from an issue-linked expected failure
- **AND** an expected failure fails the row if the defined difference no longer reproduces or another field changes
- **AND** upstream padding, opaque diagnostics and unsupported container handles stay withheld in either mode
