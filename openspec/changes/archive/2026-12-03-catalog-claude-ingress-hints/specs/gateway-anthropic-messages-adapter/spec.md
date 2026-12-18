## ADDED Requirements

### Requirement: Private client-reported inference hints

After the catalog parent and access checks, the Gateway SHALL run one private ingress step on named-catalog inference routes, selected by inbound protocol, before decoding. Recognized client hints SHALL be available as an immutable request-context snapshot to logical model middleware, without changing inference, verified identity, request correlation, public extension data, provider options or requests, responses, logs, metrics, or exports.

#### Scenario: Messages recognizes the Claude Code profile
- **WHEN** an authorized named-catalog Messages request has a single `x-claude-code-session-id` with 1–128 bytes from `A-Z`, `a-z`, `0-9`, `-` or `_`, or a single `x-claude-code-request-class` equal to `main`, `subagent`, `workflow`, `compaction` or `auxiliary`
- **THEN** the private context carries the Claude Code kind and each independently accepted, unmodified value into logical model middleware for unary and streaming calls; header names are case-insensitive

#### Scenario: Incomplete or ambiguous hints
- **WHEN** a field is absent, empty, malformed, oversized, unknown, repeated (including different casing or identical values), or comma-coalesced
- **THEN** the Gateway ignores only that field and attaches no hint if neither field is accepted; inference proceeds unchanged
- **AND** without a usable session there is no basis for session grouping, an absent class remains unknown, and no class proves a user turn

#### Scenario: No eligible profile or authorization
- **WHEN** the parent or access check fails, the operation is not named-catalog inference, or the protocol has no recognized profile
- **THEN** the Gateway attaches no hint
