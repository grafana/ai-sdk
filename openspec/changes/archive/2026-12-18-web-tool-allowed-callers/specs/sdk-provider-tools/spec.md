## ADDED Requirements

### Requirement: Anthropic web tool caller restrictions
The Anthropic adapter SHALL validate and forward optional `allowedCallers` on all six supported web search and fetch versions as `allowed_callers`, preserving an empty array and omission. Only `direct`, `code_execution_20250825`, and `code_execution_20260120` SHALL be accepted. Invalid arrays or entries SHALL fail before backend I/O. Shared Vertex and Foundry conversion SHALL preserve this behavior without changing tool betas or other arguments.

#### Scenario: Direct caller restriction
- **WHEN** a web tool supplies `allowedCallers: ["direct"]`
- **THEN** the native request SHALL include `allowed_callers: ["direct"]`

#### Scenario: Empty and omitted callers
- **WHEN** allowed callers is an empty array or absent
- **THEN** the native field SHALL respectively be an empty array or absent

#### Scenario: Malformed caller restriction
- **WHEN** allowed callers is null, a scalar, or contains an unknown or non-string entry
- **THEN** the request SHALL fail with the existing invalid tool arguments error before HTTP
