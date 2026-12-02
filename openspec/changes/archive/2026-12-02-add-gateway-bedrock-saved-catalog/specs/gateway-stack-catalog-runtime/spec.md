# Spec Delta

## MODIFIED Requirements

### Requirement: Stored catalog checked on every request
Every stack-catalog selection SHALL check the stored spec with the stack-catalog provider policy, the custom endpoint list, the shared catalog shape checks and the key check, before resolving a model. A spec that fails, or a provider whose decrypted value is missing, empty or invalid for its required credential format, SHALL fail the call with the catalog configuration category before any provider request. The failure SHALL NOT carry check messages, spec identifiers or key values.

#### Scenario: Stored catalog fails the checks
- **WHEN** a stored spec has an unknown provider type or an alias collision
- **THEN** the call SHALL fail with the catalog configuration category and its fixed document, with zero provider requests

#### Scenario: Provider without a decrypted key
- **WHEN** a catalog provider has no decrypted value, or an empty one
- **THEN** the call SHALL fail with the catalog configuration category, with zero provider requests

#### Scenario: Bedrock bundle fails stored validation
- **WHEN** the platform supplies a malformed decrypted value for a saved Bedrock instance, even if admission previously saw a valid secure name
- **THEN** selection, configured discovery and check actions SHALL fail with the fixed catalog configuration category, without attempting inference, probing inventory, or looking up alternative credentials

#### Scenario: Failure does not echo the catalog
- **WHEN** a check fails on a spec whose provider and model names and keys are sentinel values
- **THEN** no sentinel SHALL appear in the response, the logs, the metrics or Agent Observability

#### Scenario: Catalog edited between requests
- **WHEN** a catalog is valid for one request and invalid for the next
- **THEN** the first SHALL succeed and the second SHALL fail with the catalog configuration category

#### Scenario: Endpoint no longer listed
- **WHEN** a stored catalog's custom `baseURL` is not in the current list
- **THEN** the call SHALL fail with the catalog configuration category, with zero provider requests

### Requirement: Health checks use provider model listings
The action SHALL use only supported read-only provider model listings, not inference. A valid listing response SHALL confirm that the listing request was accepted, and only an exact match on the configured backend model ID SHALL count as listed. A match SHALL NOT attest to inference, quota, billing, or capability support.

#### Scenario: Catalog has primary and fallback models
- **WHEN** a catalog has primary and fallback targets sharing a provider with a supported listing
- **THEN** both SHALL be evaluated independently using the same listing traversal for that provider, not a call per model

### Requirement: List one saved provider's models
The `available-models` action SHALL accept exactly one `provider` query parameter naming a provider in the checked parent catalog and no body. It SHALL run the same stored-catalog preflight as selection and health before serving a listing, use only the named provider's saved key and validated destination, and never accept draft configuration or credentials. The action SHALL NOT run inference or modify the catalog.

#### Scenario: List one of two accounts of the same type
- **WHEN** a valid caller asks for one named provider in a saved catalog whose type supports listing
- **THEN** the action SHALL use that provider's account only and SHALL NOT substitute another provider's key or ambient credentials

#### Scenario: Browse before adding any models
- **WHEN** a valid caller asks for a provider with a supported listing in a saved catalog that has no configured models
- **THEN** the action SHALL list that provider's inventory using the usual listing rules

#### Scenario: Invalid input
- **WHEN** the action receives a body, a missing or invalid selector, duplicate selectors, or extra parameters
- **THEN** it SHALL return a fixed `400` with no provider request

#### Scenario: Unknown provider
- **WHEN** the selector is valid but absent from an otherwise valid catalog
- **THEN** the action SHALL return a fixed `404` with no provider request

#### Scenario: Invalid stored configuration
- **WHEN** the saved catalog fails shared shape, endpoint or key checks
- **THEN** the action SHALL return a fixed `424` without contacting the provider

## ADDED Requirements

### Requirement: Saved Bedrock serves explicit catalog targets
The catalog's `language-model`, `v1/messages` and `v1/chat/completions` routes SHALL use signed regional Bedrock Converse for explicitly listed Bedrock targets. The usual routing controls, tool mappings, stream semantics and fallback limits SHALL apply. Bedrock SHALL NOT serve an unlisted selector. No Bedrock listing permission SHALL be needed to invoke a listed target.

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

### Requirement: Saved Bedrock attempt evidence is credential-safe
Saved Bedrock calls SHALL preserve the existing safe native failure and attempt projection. Responses, logs, traces, metrics and private evidence SHALL NOT contain the bundle, credential components or signing material. These calls SHALL NOT write private physical attempts.

#### Scenario: Upstream diagnostics echo the signature or component values
- **WHEN** a provider HTTP or stream failure contains credential or signing values, including supported escaped forms
- **THEN** no such values SHALL appear in failure evidence or projected metadata, while the existing safe status and retryability behavior is retained

#### Scenario: Supported native evidence
- **WHEN** a ProviderWire call to a saved Bedrock alias succeeds directly or after an eligible fallback
- **THEN** its overview SHALL distinguish requested alias, canonical route and actual candidates, and the result SHALL retain supported native metadata, usage and tool content

### Requirement: Inventory and health report unsupported saved Bedrock listing honestly
Until Bedrock listing is supported, a valid saved Bedrock provider's inventory SHALL be `notChecked` with no IDs. Health SHALL report `notChecked` for the provider and its configured targets. Neither route SHALL contact Bedrock or infer model access from this result. Listed model selection SHALL stay independent of both actions.

#### Scenario: Check a valid Bedrock instance before listing support
- **WHEN** an authorized caller requests inventory or health for a valid saved Bedrock provider
- **THEN** the response SHALL be non-cacheable and SHALL report `notChecked`, with zero AWS requests, while explicitly listed models remain available for invocation
