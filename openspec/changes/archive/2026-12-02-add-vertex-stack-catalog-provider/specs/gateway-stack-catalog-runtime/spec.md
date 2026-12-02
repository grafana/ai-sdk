## ADDED Requirements

### Requirement: Saved Vertex credentials belong to the call
A stack-catalog Vertex candidate SHALL use the shared inference path with only the selected instance's saved credential from the verified parent. The Gateway SHALL build the SDK service-account key from the typed fields and fixed `https://oauth2.googleapis.com/token` endpoint. It SHALL NOT use ADC, ambient quota, operator providers, or caller credentials. Models, keys and token sources SHALL NOT outlive the call, including SSE.

#### Scenario: Same names in concurrent calls
- **WHEN** two authorized calls select catalogs with the same provider name and model ID but different saved accounts, and an operator provider also uses those names
- **THEN** each call SHALL use only its own saved account and target

#### Scenario: Credential rotated while the previous token is valid
- **WHEN** Grafana passes a new saved credential and spec after an edit
- **THEN** the next call SHALL build from the new spec and credential, even when the old token is unexpired
- **AND** a previously authorized stream MAY finish on its old snapshot

### Requirement: Validate selected decrypted Vertex credentials
After authorized decryption, selection SHALL recheck the current spec and nonempty key set. It SHALL validate the local credential material for Vertex candidates retained by routing, before any provider request. A failed check SHALL yield the fixed catalog configuration error without parser, SDK or credential details.

#### Scenario: Required key or selected credential is unusable locally
- **WHEN** a decrypted key is missing or empty or a retained Vertex candidate's decrypted credential is malformed
- **THEN** selection SHALL fail with the fixed nonretryable catalog configuration error (`424`) with no token or inference request

#### Scenario: A candidate is filtered out
- **WHEN** an otherwise valid catalog has a Vertex candidate excluded by the routing controls
- **THEN** selection SHALL NOT build that candidate or try its credential

### Requirement: Vertex token exchange failures are safe upstream errors
Vertex token exchange SHALL be lazy, bounded and nonredirecting. A rejected exchange SHALL use the shared Vertex upstream error projection before capture, separate from local validation, caller permission and inference errors. Cancellation, timeouts, attempt eligibility and post-commit stream behavior SHALL retain existing Gateway semantics.

#### Scenario: Token rejected before inference
- **WHEN** Google rejects the saved account's token exchange
- **THEN** that attempt SHALL NOT send an inference request or leak credential fields, assertions, tokens, raw OAuth responses or URLs to public error evidence, plugin logs, metrics or observability
- **AND** a single-candidate rejection SHALL return the generic safe upstream error (`502`) rather than the local catalog configuration error (`424`)

#### Scenario: Native inference succeeds after token exchange
- **WHEN** an authorized catalog call presents a token from its saved account and Vertex succeeds
- **THEN** the response SHALL preserve the established inference output and attempt identity of the existing adapter and protocol

### Requirement: No Vertex listing probe until inventory is supported
Without an implemented Vertex listing adapter, the existing health and available-models actions SHALL NOT contact Google for Vertex, whether to exchange a token, list, or run inference. They SHALL preserve their existing authorization, preflight and response contracts for other providers.

#### Scenario: Authorized writer requests health
- **WHEN** health is run on a valid saved catalog that includes Vertex
- **THEN** the Vertex provider and its individual primary or fallback targets SHALL report `notChecked` and any other providers SHALL retain their existing behavior

#### Scenario: Unsupported providers do not consume probe slots
- **WHEN** unsupported providers sort before providers with a listing adapter
- **THEN** health SHALL count only supported providers against the provider probe cap and retain all unsupported providers and targets as `notChecked`

#### Scenario: Authorized writer lists one Vertex provider
- **WHEN** an authorized available-models request selects a saved Vertex provider
- **THEN** it SHALL return `notChecked` and an empty `modelIds` array with no Vertex provider requests

## MODIFIED Requirements

### Requirement: Qualified unlisted stack-catalog selectors
After listed lookup misses, split `<instance>/<model-id>` at the first slash. Both the full selector and suffix SHALL meet the shared public-ID rule. The named instance SHALL have `serveAllModels` enabled and the suffix SHALL NOT be blocked. Vertex SHALL also block exact, case-sensitive matches of resolved IDs on that instance. Use the full selector as canonical ID and the literal suffix as backend ID with that instance's saved key and destination. Selection SHALL NOT consult inventory.

#### Scenario: Two instances of the same provider type are enabled
- **WHEN** a call requests `team-openai/org/new-model` and the catalog has enabled `team-openai` and `other-openai` instances but has no listed models
- **THEN** it SHALL select `org/new-model` with `team-openai`'s key only, with `team-openai/org/new-model` as the canonical ID
- **AND** requesting `org/new-model` without the instance qualifier SHALL fail as unknown if `org` is not an enabled instance

#### Scenario: Blocked, disabled or malformed unlisted selector
- **WHEN** there is no listed match and the request names a blocked ID, an instance that is unknown or off, or a missing or invalid suffix
- **THEN** the call SHALL fail with `404 model_not_found`, without building a candidate or contacting a provider

#### Scenario: Prefix or case differs from a blocked ID
- **WHEN** a valid unlisted selector's ID has a blocked ID as a proper prefix or differs only in case, with no exact resolved-ID match on Vertex
- **THEN** the blocklist SHALL NOT prevent selecting that ID

#### Scenario: Qualified Vertex spelling resolves to a blocked backend
- **WHEN** an unlisted `team-vertex/claude-sonnet-4-5` is requested and `team-vertex` blocks `claude-sonnet-4-5@20250929`
- **THEN** selection SHALL return `404 model_not_found` before constructing a candidate or contacting Google
- **AND** a different Vertex version or another instance that is not blocked SHALL remain eligible under the existing rules
