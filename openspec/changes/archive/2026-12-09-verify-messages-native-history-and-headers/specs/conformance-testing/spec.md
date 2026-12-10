## MODIFIED Requirements

### Requirement: Official recorded Messages profiles

The inbound harness SHALL audit recorded Messages cases independently of Chat.
Acquisition SHALL use the pinned official SDK on the explicit compatibility
API version. Missing, stale or partial evidence SHALL fail verification.

#### Scenario: Text and history

- **WHEN** a declared Messages request uses string content or explicit text blocks
- **THEN** acquisition and direct replay SHALL preserve the declared shape and ordered history
- **AND** mounted native comparison SHALL report equivalent string-to-block conversion or coalescing of contiguous plain-text turns of the same role without accepting any changed text, order or metadata

#### Scenario: Native tool negotiation

- **WHEN** an applicable Messages case declares client function tools on a model that requires a beta header in the native provider profile
- **THEN** the official SDK SHALL send that header explicitly and the recorder SHALL verify and preserve the observed value
- **AND** mounted replay SHALL compare the header and the tool declarations without deleting either from the evidence
- **AND** a text-only case SHALL NOT send the tool beta

#### Scenario: Unary and streamed tool responses

- **WHEN** a declared case includes a unary request or numbered streamed client-tool exchanges
- **THEN** the recorder SHALL retain the complete native JSON entity or each ordered response respectively
- **AND** each continuation SHALL use actual SDK-observed assistant calls and IDs with their validated fixture-owned local results
- **AND** every materialized request SHALL be guarded before outbound I/O, including appended tool results

#### Scenario: Separate acquisition and proof

- **WHEN** a profile has no complete live acquisition or a case fails replay
- **THEN** the harness SHALL report the missing or mismatched evidence and SHALL NOT call an offline control a live or mounted pass
