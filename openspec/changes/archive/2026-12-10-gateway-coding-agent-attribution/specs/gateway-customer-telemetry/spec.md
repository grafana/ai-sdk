## MODIFIED Requirements

### Requirement: Customer recording on shared inference routes

The Gateway SHALL acquire authorized customer signal bindings only for request BYOK and stack catalog selections, using the verified caller on the shared logical model path. The first call after successful cold resolution SHALL be observed. The configured producer SHALL use the generation middleware with an isolated metadata-only client, an independently sampled customer trace and independently authorized model metrics.

#### Scenario: Unary or completed stream
- **WHEN** an eligible customer makes a supported model request
- **THEN** one canonical generation span carries normalized usage and completion state, with a request-scoped conversation ID for generic calls or the derived session ID for attributed calls
- **AND** streaming uses the final reported response usage and releases each lease exactly once after observation, including EOF, cancellation and failure

#### Scenario: Configured accounts on a customer stack
- **WHEN** a unary or streaming call uses configured operator accounts, including on a stack with active customer exporters
- **THEN** the Gateway SHALL skip customer settings lookup and customer signal recording while preserving inference and operator observation

#### Scenario: Isolated execution and delivery
- **WHEN** a customer signal is disabled, unavailable or its exporter fails
- **THEN** inference and operator recording retain their own context, credentials and result
- **AND** no fallback destination receives the signal

#### Scenario: Metadata-only capture
- **WHEN** a native request, response or error includes content, credentials or arbitrary metadata
- **THEN** customer signals contain only the reviewed generation fields and metric dimensions

## ADDED Requirements

### Requirement: Customer coding-agent attribution profile

The `metadata-only-v3` customer profile SHALL attribute authorized named-catalog calls only with valid session evidence and a verified typed user or service-account principal. It SHALL preserve request correlation and one generation per logical call, without exporting raw session hints or forwarding attribution headers.

#### Scenario: Stock agent evidence

- **WHEN** catalog Messages receives a valid Claude Code session header or catalog Chat Completions receives a valid OpenCode session header or Pi session-affinity header with the exact Pi marker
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
