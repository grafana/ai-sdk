## ADDED Requirements

### Requirement: Private client-reported Claude Code hint

Only after parent validation and caller access on the named-catalog Messages route, the Gateway SHALL attach an accepted Claude Code hint to private request context before decoding. The hint SHALL NOT affect inference, verified identity or request correlation, nor enter call options, provider requests, public extension data, responses, logs, metrics or exports.

#### Scenario: Accepted hint
- **WHEN** a single `x-claude-code-session-id` header (case-insensitive name) with 1–128 bytes from `A-Z`, `a-z`, `0-9`, `-` or `_` is available on an authorized named-catalog Messages request
- **THEN** the private context carries the bounded Claude Code agent kind and unmodified session value into the adapter for unary and streaming calls, with no inferred parent or other profile

#### Scenario: Hint not accepted
- **WHEN** the hint is absent, empty, malformed, oversized, repeated (including different casing or identical values), or comma-coalesced
- **THEN** the Gateway attaches no hint and proceeds with the ordinary inference path

#### Scenario: Other routes or denied caller
- **WHEN** the request is not an authorized named-catalog Messages request with a validated parent
- **THEN** the Gateway does not attach the hint
