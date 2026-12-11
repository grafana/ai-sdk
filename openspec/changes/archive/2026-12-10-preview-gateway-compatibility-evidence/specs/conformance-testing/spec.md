## ADDED Requirements

### Requirement: Offline Gateway compatibility evidence preview

The repository SHALL provide an opt-in preview that projects one existing recorded inbound or standalone ProviderWire conformance report to versioned JSON and Markdown. The preview SHALL identify its scope and describe execution evidence, not product support.

#### Scenario: Project a scoped attempt

- **WHEN** a contributor previews one Gateway report
- **THEN** the preview shows recognized row identities, client pins where evidenced, row outcomes, invocation and matching evidence counts
- **AND** it distinguishes an uninvoked selected row from a failed comparison or a combination outside the inventory
- **AND** it does not infer a refusal or capability from outcomes or diagnostics

#### Scenario: Do not overstate a run

- **WHEN** selection is filtered, evidence is partial, a row was not invoked, the tested checkout was dirty, or source, pin or provenance cannot be verified
- **THEN** the preview does not claim a complete pass and makes the limitation visible
- **AND** caller-supplied CI metadata is separate from report facts and binds only the supplied attempt

#### Scenario: Match passing row evidence

- **WHEN** the preview checks a passing row
- **THEN** its native request count matches the fixture replay inputs
- **AND** an inbound row has one captured SDK exchange and one successful native credential-role check per request, with an affirmative aggregate credential result
- **AND** a standalone ProviderWire row's replay route identifies the same row and provider
- **AND** missing or contradictory evidence prevents a complete pass without changing the recorded outcome of the row

#### Scenario: Safe preview data

- **WHEN** the source evidence contains logs, payloads, arbitrary labels or unsafe paths
- **THEN** the preview does not include those values
- **AND** a local row evidence link is emitted only for a matching safe sibling artifact
- **AND** previewing the report does not contact CI or change any existing gate or publication behavior
