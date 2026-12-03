## ADDED Requirements

### Requirement: Explicit operator Vertex account configuration

The startup operator catalog SHALL accept named `type: vertex` providers
with explicit `project`, `location` and `auth`. `service-account` SHALL
require `serviceAccountKeyEnv` to resolve to a valid Google service-account
key. `deployment-identity` SHALL forbid that reference and resolve only
operator-managed ADC. Missing or invalid key material SHALL NOT select ADC.

#### Scenario: Invalid shape or credential fails before readiness

- **WHEN** auth is omitted or unknown, both credential sources are specified, a required key reference or value is missing, or the service-account key is malformed or selects a noncanonical token destination
- **THEN** startup SHALL reject the configuration with a credential-safe error and SHALL NOT send an inference request
- **AND** shape errors SHALL be detected before secret lookup; Vertex SHALL NOT accept inline keys or other provider types' API-key, endpoint or capability overrides

#### Scenario: Existing API-key rules remain fail closed

- **WHEN** a provider has an unrecognized type, or an `anthropic`, `openai` or `openai-compatible` provider lacks its required `apiKeyEnv` reference or resolved key
- **THEN** startup SHALL reject it before provider I/O; the Vertex auth modes SHALL NOT apply to those types

#### Scenario: An explicit key coexists with deployment credentials

- **WHEN** a valid service-account key is configured and deployment ADC is also available
- **THEN** the selected Vertex candidate SHALL use only the configured key and SHALL NOT resolve ADC, including after a key-flow failure

#### Scenario: Other account sources cannot borrow operator credentials

- **WHEN** a caller has Cloud request BYOK or saved catalog account access
- **THEN** that access SHALL NOT expose or borrow the operator's Vertex instance, credential or deployment identity

### Requirement: Vertex native destinations and bounded account transport

The Gateway SHALL use built-in Google HTTPS model endpoints over its
bounded transport with zero SDK retries. Explicit-key token exchange SHALL
use only `https://oauth2.googleapis.com/token` with bounded HTTP I/O
independent of any one attempt. Every attempt SHALL have a bounded token
wait. Credentials SHALL remain scoped to the configured account.

#### Scenario: Publisher belongs to the model target

- **WHEN** an operator primary or fallback references a Vertex instance
- **THEN** the target SHALL require the exact publisher `anthropic` and a bare native `model` ID; the connection SHALL NOT accept a publisher
- **AND** missing, empty, null, or unsupported publishers SHALL fail startup before credential lookup; non-Vertex targets SHALL omit the field
- **AND** duplicate destinations and candidate construction SHALL distinguish publisher from the instance and model, without changing the `vertex` routing slug

#### Scenario: The configured target is validated

- **WHEN** startup validates a Vertex destination
- **THEN** project and model SHALL be safe path segments and location a single DNS label
- **AND** syntactically valid model IDs SHALL NOT require membership of a curated list

#### Scenario: Both auth modes reach the native boundary

- **WHEN** an authenticated caller invokes a configured Vertex candidate in unary or streaming mode
- **THEN** the Google bearer token SHALL come from that instance's selected credential source
- **AND** the request SHALL target the configured project and location and the SDK-resolved Claude ID with `:rawPredict` or `:streamRawPredict` respectively
- **AND** the request SHALL carry the Vertex Anthropic version in the body, with no model field, direct Anthropic key or version header, or default beta query

#### Scenario: An attempt is canceled while a token is refreshing

- **WHEN** an attempt is canceled while waiting on a cold or expired token
- **THEN** its wait SHALL remain bounded and the canceled attempt SHALL NOT start model I/O
- **AND** a canceled caller SHALL NOT poison the refresh for another caller

#### Scenario: Provider-owned credential retrieval outlasts the wait deadline

- **WHEN** the deployment credential source has not returned at the token-wait deadline
- **THEN** the caller SHALL stop waiting without inference on that candidate
- **AND** the SDK SHALL retain the single in-flight refresh slot for that constructed model until the source returns, without spawning a replacement

#### Scenario: Credential retrieval fails before inference

- **WHEN** a configured Vertex unary call or stream setup fails during credential retrieval
- **THEN** the candidate SHALL pass only a safe auth failure or context outcome into routing and attempt observation, without retaining the underlying credential error, body or cause
- **AND** existing retry and attribution rules SHALL still apply; native inference responses and caller-owned request metadata SHALL NOT be rewritten

### Requirement: Vertex candidates stay in configured discovery and execution

Vertex primary and fallback candidates SHALL use the existing configured
authorization, route selection, attempt, diagnostic and observation
contracts. Discovery SHALL use the existing published fields with the
configured provider-instance name, provider slug `vertex`, publisher and bare
configured model ID. Attempt evidence SHALL report publisher separately from
provider and model ID. Neither projection SHALL add account settings or credentials.

#### Scenario: A public alias uses Vertex in a mixed-provider route

- **WHEN** an authorized caller discovers and invokes the alias
- **THEN** discovery SHALL describe the canonical ID, alias and configured candidates without invoking inference
- **AND** the existing fallback rules SHALL govern each actual attempt, including no replay after commitment or provider effects
- **AND** the returned native model identity SHALL be preserved independently of the alias, configured candidates and canonical observation identity
