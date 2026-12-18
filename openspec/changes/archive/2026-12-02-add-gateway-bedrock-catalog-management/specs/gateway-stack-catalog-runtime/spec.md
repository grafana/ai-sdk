## MODIFIED Requirements

### Requirement: Saved Bedrock serves explicit catalog targets
The catalog's `language-model`, `v1/messages` and `v1/chat/completions` routes SHALL use signed regional Bedrock Converse for explicitly listed Bedrock targets. The usual routing controls, tool mappings, stream semantics and fallback limits SHALL apply. Bedrock SHALL also serve eligible qualified targets from opted-in saved instances. No Bedrock listing permission SHALL be needed for either selection.

#### Scenario: Same alias in different tenants
- **WHEN** two authorized requests in distinct tenants use the same catalog name, provider instance name and alias with different saved accounts
- **THEN** only each verified parent's provider account and region SHALL determine its outbound request, regardless of any matching operator alias or ambient AWS credentials

#### Scenario: Precommit fallback and postcommit failure
- **WHEN** a mapped tool call or tool-result request receives a fallback-eligible Bedrock failure before commitment
- **THEN** any subsequent attempt SHALL use the next eligible candidate of that same catalog with its own saved credential
- **AND** an attempt that commits streamed output or effects before failing SHALL NOT be replayed or trigger a later attempt

#### Scenario: AWS refuses the saved credential
- **WHEN** the configured AWS destination denies a shape-valid credential or it has expired
- **THEN** the attempt SHALL use the existing safe native failure path, and SHALL NOT switch identities except through an eligible explicit catalog fallback

#### Scenario: Manual target after failed listing
- **WHEN** Bedrock listing is denied, incomplete or exceeds a budget
- **THEN** a saved listed route or an otherwise eligible qualified selector SHALL still resolve without any listing call

### Requirement: Closed health results for the saved catalog
On an accepted check the response SHALL be non-cacheable `200` JSON with `providers` mapping provider names to statuses, and `models` mapping canonical model IDs to a `primary` status and ordered `fallback` statuses. Statuses SHALL use only `ok`, `invalidKey`, `unknownModel`, `unreachable`, `refused`, and `notChecked`. The provider map SHALL also allow `partial` for Bedrock only. Aliases SHALL NOT produce separate model entries.

#### Scenario: Catalog without providers
- **WHEN** a health check targets a stored catalog that has no providers
- **THEN** it SHALL return the fixed catalog configuration error (`424`) without contacting any provider

#### Scenario: Provider with no configured targets
- **WHEN** a health check probes a connected non-Bedrock provider that is neither a primary nor a fallback of any configured model
- **THEN** it SHALL check the first listing page with the same provider outcomes as other providers, SHALL NOT request another page, and SHALL NOT emit any target statuses for that provider

#### Scenario: Accepted native listing
- **WHEN** an official non-Bedrock endpoint returns a valid model listing
- **THEN** its provider status SHALL be `ok` and listed targets SHALL be `ok`
- **AND** unmatched targets SHALL be `unknownModel` only if the listing is complete, otherwise `notChecked`

#### Scenario: Accepted listing on a custom endpoint
- **WHEN** an allowed custom endpoint returns a valid listing
- **THEN** its provider and listed targets SHALL be `ok`, but unmatched targets SHALL be `notChecked` because completeness is not assured

#### Scenario: Listing fails before any valid page
- **WHEN** the provider returns `401`, denies or throttles the request, or fails at the transport level or with an upstream server error
- **THEN** the provider status SHALL be `invalidKey`, `refused`, or `unreachable` respectively, and the corresponding targets SHALL be `notChecked`

#### Scenario: Custom endpoint does not implement listing
- **WHEN** an allowed custom endpoint responds with `404`, `405`, or `501` to its listing request
- **THEN** its provider and all corresponding targets SHALL be `notChecked`

#### Scenario: Later page fails
- **WHEN** a non-Bedrock listing fails after at least one valid page
- **THEN** the provider and the already observed targets SHALL remain `ok` and unobserved targets SHALL be `notChecked`

### Requirement: Qualified unlisted stack-catalog selectors
After listed lookup misses, split `<instance>/<model-id>` at the first slash. Both full selector and suffix SHALL meet public-ID rules; the instance SHALL opt in and the suffix SHALL NOT be blocked. Bedrock SHALL also check saved target grammar and its exact block key. Use the full selector as canonical ID and the literal suffix as backend ID, with that instance's saved credential and destination. Selection SHALL NOT consult inventory.

#### Scenario: Two instances of the same provider type are enabled
- **WHEN** a call requests `team-openai/org/new-model` and the catalog has enabled `team-openai` and `other-openai` instances but has no listed models
- **THEN** it SHALL select `org/new-model` with `team-openai`'s key only, with `team-openai/org/new-model` as the canonical ID
- **AND** requesting `org/new-model` without the instance qualifier SHALL fail as unknown if `org` is not an enabled instance

#### Scenario: Blocked, disabled or malformed unlisted selector
- **WHEN** there is no listed match and the request names a blocked ID, an instance that is unknown or off, or a missing or invalid suffix
- **THEN** the call SHALL fail with `404 model_not_found`, without building a candidate or contacting a provider

#### Scenario: Prefix or case differs from a blocked ID
- **WHEN** a valid unlisted selector's ID has a blocked ID as a proper prefix or differs only in case
- **THEN** the blocklist SHALL NOT prevent selecting that ID

#### Scenario: Qualified Bedrock ARN, fallback and alias precedence
- **WHEN** a qualified-looking name is a listed ID or alias
- **THEN** listed resolution SHALL win
- **AND** otherwise an eligible qualified selector, including a valid ARN suffix with a slash, SHALL use the unchanged literal suffix and the selected saved account; a blocked fallback entry SHALL fail as unknown before invocation

## ADDED Requirements

### Requirement: Signed Bedrock inventory uses only the verified parent
Bedrock inventory, explicit health and opted-in catalog discovery SHALL list the checked saved provider's account using that instance's source region and SigV4 bundle, including its session token when present. They SHALL NOT run inference, probe IAM/STS, use draft values, switch accounts or regions, follow redirects or retry failed requests. Save and admission SHALL NOT contact AWS.

#### Scenario: Exact native control-plane operations
- **WHEN** the checker probes a valid Bedrock instance
- **THEN** it SHALL sign bodyless HTTPS GETs to the fixed regional Bedrock control plane for `/foundation-models?byOutputModality=TEXT` and `/inference-profiles?maxResults=100`, using signing service `bedrock`
- **AND** any profile continuation SHALL pass its opaque token in one encoded `nextToken` query parameter; a foundation request SHALL NOT paginate

#### Scenario: Same provider name and overlapping catalog names
- **WHEN** two authorized tenants list identically named providers under their own checked catalogs
- **THEN** each request SHALL use only its own catalog instance's saved credential and endpoint, even if ambient AWS or operator credentials exist
- **AND** an unauthorized, unverified or invalid parent SHALL make no AWS request

### Requirement: Bound Bedrock inventory and return safe exact spellings
One Bedrock traversal SHALL share the existing provider and action budgets, limit foundation to one request and profiles to two pages, and retain only safe exact IDs or ARNs from the selected summary fields. Duplicate strings SHALL be returned once. Nested profile destinations, cursors, signing data and raw upstream diagnostics SHALL NOT appear in responses or telemetry.

#### Scenario: Both sources finish or return empty arrays
- **WHEN** both sources exhaust their results with no omissions
- **THEN** inventory SHALL return `ok` and a sorted array of at most 512 distinct exact safely observed spellings, including `[]` for an empty result

#### Scenario: Invalid cursor, first-source denial or exhausted budget
- **WHEN** an accepted list has an unsafe or repeated continuation, one source fails or is omitted, or a budget prevents complete traversal
- **THEN** any safe IDs from accepted responses SHALL be preserved as `partial`; if no response was accepted, inventory SHALL return a fixed failure or `notChecked` with an empty array
- **AND** an unsafe or repeated cursor SHALL NOT be followed

#### Scenario: Claim-free listing projection
- **WHEN** a foundation row or system/application profile appears in any accepted list
- **THEN** its presence SHALL NOT claim Converse, streaming, tool, billing, quota or inference permission support

### Requirement: Bedrock health reports evidence for both sources
An explicit authorized Bedrock health check SHALL derive provider status from both scoped listing sources, and SHALL evaluate each configured primary and fallback by exact observed ID or ARN. Provider `ok` requires both sources to complete without omissions. No match or other result SHALL imply inference access or unavailability.

#### Scenario: Partial evidence
- **WHEN** at least one response was accepted but either source did not complete
- **THEN** the provider SHALL be `partial`, exact safe observations SHALL be `ok`, and unobserved targets SHALL be `notChecked`

#### Scenario: Both sources are complete
- **WHEN** both sources complete with no omissions
- **THEN** exact safe observations SHALL be `ok` and unobserved targets SHALL be `unknownModel` only in the sense of not listed in this inventory

#### Scenario: No accepted response
- **WHEN** neither source supplies an accepted response
- **THEN** the provider SHALL return the most specific fixed outcome in the order `invalidKey`, `refused`, `unreachable`, `notChecked`, and all targets SHALL be `notChecked`
- **AND** denial with HTTP 403 alone SHALL NOT be reported as `invalidKey`

#### Scenario: No configured targets
- **WHEN** an explicit health check includes an admitted Bedrock instance with no targets
- **THEN** the traversal SHALL attempt at most the first response from each source within budget, SHALL NOT follow a profile cursor, and SHALL report `partial` rather than `ok` if a further page is indicated

## REMOVED Requirements

### Requirement: Inventory and health report unsupported saved Bedrock listing honestly
**Reason**: The control-plane listing is supported; unconditional non-probing placeholders apply only to the earlier backend.
**Migration**: Use the existing saved-catalog health and inventory actions with the new bounded listing semantics; no credential, role or route migration.
