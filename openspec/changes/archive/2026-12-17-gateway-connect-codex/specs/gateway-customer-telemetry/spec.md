## MODIFIED Requirements

### Requirement: Customer coding-agent attribution profile

The `metadata-only-v3` customer profile SHALL attribute authorized named-catalog calls only with valid session evidence and a verified typed user or service-account principal. It SHALL preserve request correlation and one generation per logical call, without exporting raw session hints or forwarding attribution headers.

#### Scenario: Stock agent evidence

- **WHEN** catalog Messages receives a valid Claude Code session header or catalog Chat Completions receives a valid OpenCode session header or Pi session-affinity header with the exact Pi marker, or catalog Responses receives a valid singleton `Session-Id` with the exact singleton `X-Grafana-Coding-Agent: codex` marker
- **THEN** customer generations carry a hashed session and closed agent name, with `claude-code/subagent` only for the recognized Claude subagent class
- **AND** missing or invalid session evidence, or competing valid OpenCode and Pi profiles on the same call, leaves a generic call-only generation

#### Scenario: Session isolation

- **WHEN** the same native session hint appears under different typed principals, catalogs or base agents
- **THEN** the conversation IDs differ within a tenant; each is a domain-separated SHA-256 of an unambiguously encoded tuple of typed principal, catalog, base agent and native session ID
- **AND** tenants remain isolated by their customer delivery bindings

#### Scenario: Best-effort owner

- **WHEN** an attributed Cloud service-account generation has a verified numeric subject and matching authenticated stack and UID
- **THEN** a bounded cached read through the existing issuer MAY add `agento11y.user.id` from the exact `coding-agent-<uid>` account name only after validating the returned account ID, UID and org
- **AND** any unavailable or mismatched evidence leaves the owner absent without affecting inference or generation delivery

#### Scenario: Metadata-only generation and measured token totals

- **WHEN** an attributed call finishes, falls back or is canceled
- **THEN** the existing logical generation, candidate metadata and measurement behavior is preserved
- **AND** token histograms may carry only the closed base-agent dimension and constant inclusive token semantics in addition to their existing dimensions
- **AND** no new payload, owner, session, repository or branch labels or operator fields are emitted
