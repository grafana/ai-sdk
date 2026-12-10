## ADDED Requirements

### Requirement: Official recorded Messages profiles

The inbound harness SHALL audit recorded Messages cases independently of Chat.
Acquisition SHALL use the pinned official SDK on the explicit compatibility
API version. Missing, stale or partial evidence SHALL fail verification.

#### Scenario: Text and history

- **WHEN** a declared Messages request uses string content or explicit text blocks
- **THEN** acquisition and direct replay SHALL preserve the declared shape and ordered history
- **AND** a mounted native string-to-text-block mapping SHALL be reported separately and accepted only for exactly equivalent text in the same position

#### Scenario: Unary and streamed tool responses

- **WHEN** a declared case includes a unary request or numbered streamed client-tool exchanges
- **THEN** the recorder SHALL retain the complete native JSON entity or each ordered response respectively
- **AND** each continuation SHALL use actual SDK-observed assistant calls and IDs with their fixture-owned local results
- **AND** every materialized request SHALL be guarded before outbound I/O, including appended tool results

#### Scenario: Separate acquisition and proof

- **WHEN** a profile has no complete live acquisition or a case fails replay
- **THEN** the harness SHALL report the missing or mismatched evidence and SHALL NOT call an offline control a live or mounted pass
