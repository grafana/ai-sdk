# gateway-model-catalog-kind Specification

## Purpose
Lets a stack store AI Gateway model catalogs, with provider API keys held as Grafana secure values, as validated and access-controlled App Platform resources.

## Requirements

### Requirement: ModelCatalog resource
The Gateway's API group SHALL serve a namespaced `ModelCatalog` kind in version `v1alpha1` that is not folder-scoped. Its `spec` SHALL describe providers, models, aliases, primaries and fallbacks with the same field names as the operator catalog document, without `apiKeyEnv`. It SHALL NOT contain Bedrock credential fields.

#### Scenario: Catalog saved without a folder
- **WHEN** a writer creates a `ModelCatalog` without a folder annotation
- **THEN** it SHALL be stored in the request namespace

#### Scenario: Catalog with a folder annotation
- **WHEN** a writer creates a `ModelCatalog` that names a folder
- **THEN** the platform SHALL refuse it

#### Scenario: Operator catalog document as a spec
- **WHEN** a valid operator catalog document uses only stack-supported settings, omits `apiKeyEnv`, and is submitted as a `spec` with listed custom endpoints and one secure value per provider
- **THEN** the catalog SHALL be accepted

### Requirement: Stack catalog provider policy
Admission SHALL accept only provider types `anthropic`, `bedrock`, `openai`, `openai-compatible` and `vertex`, and provider names that are DNS labels: 1 to 63 lowercase ASCII letters, digits or `-`, starting and ending with a letter or digit.

#### Scenario: Compatible provider type
- **WHEN** a catalog provider has type `openai-compatible` with a listed `baseURL`
- **THEN** the write SHALL be accepted

#### Scenario: Unknown provider type
- **WHEN** a catalog provider has an unknown type
- **THEN** the write SHALL be refused

#### Scenario: Provider name outside the pattern
- **WHEN** a provider name contains an uppercase letter, `.`, `_`, `/` or a space, or exceeds 63 characters
- **THEN** the write SHALL be refused

### Requirement: Shared catalog shape validation
A stack catalog SHALL require `spec.providers` and `spec.models` maps with at least one provider. The model map MAY be empty. Admission SHALL apply the shared checks to entries that are present: provider shape, required model fields, provider references, unique candidates, public ID and alias syntax and collisions, discovery cardinality and attempt bounds, and discovery text bounds. The operator catalog SHALL retain its own startup and credential checks.

#### Scenario: No providers or models
- **WHEN** a writer creates or updates a stack catalog without providers, even if it has no resulting secure keys
- **THEN** admission SHALL refuse the write

#### Scenario: Missing or null map
- **WHEN** a write omits a required map or sends it as null
- **THEN** the write SHALL be refused

#### Scenario: Provider connected before adding a model
- **WHEN** a writer creates or updates a stack catalog with an empty model map and one secure value for each valid provider with no extra secure values
- **THEN** admission SHALL accept the write

#### Scenario: Unknown provider reference
- **WHEN** a model's primary or fallback names a provider the catalog does not declare
- **THEN** the write SHALL be refused

#### Scenario: Alias collision
- **WHEN** an alias equals another model's ID or alias
- **THEN** the write SHALL be refused

#### Scenario: Too many attempts
- **WHEN** a model's primary and fallbacks exceed the provider attempt bound
- **THEN** the write SHALL be refused

### Requirement: One secure value per provider
Each provider's credential SHALL be a secure value whose key is the provider name. For Bedrock that value is one SigV4 bundle. After an operation, the resource's secure keys and its providers SHALL match one to one. In catalog responses, secure values SHALL contain only their names, never credential material.

#### Scenario: Key created inline
- **WHEN** a writer creates a catalog with `secure.<provider>.create`
- **THEN** the platform SHALL store a secret, and reads of the catalog SHALL return only `secure.<provider>.name`

#### Scenario: Provider without a key
- **WHEN** a provider has no secure value after the operation
- **THEN** the write SHALL be refused

#### Scenario: Key without a provider
- **WHEN** a secure key names no provider
- **THEN** the write SHALL be refused

### Requirement: Secure values merged on update
On update, admission SHALL compute the resulting secure keys as the platform will store them: the stored keys, plus keys the update creates or keeps by their unchanged stored name, minus keys it removes. It SHALL check the one-to-one rule against that result.

#### Scenario: Update omits secure values
- **WHEN** a writer performs an otherwise valid update without `secure`, retaining each provider's credential format
- **THEN** the stored secure values SHALL be kept and the update SHALL pass

#### Scenario: Removing a key a provider uses
- **WHEN** an update sets `secure.<provider>.remove` while the provider stays in the spec
- **THEN** the update SHALL be refused

#### Scenario: Removing a provider and its key
- **WHEN** an update removes a provider from the spec and sets `remove` on its secure key
- **THEN** the update SHALL pass

#### Scenario: Replacing a key
- **WHEN** an otherwise valid update sets a complete `create` value for the provider's credential format on a stored key
- **THEN** the update SHALL pass and replace that value as a whole

#### Scenario: Read, modify and write
- **WHEN** an otherwise valid update sends back a catalog with each stored secure value name unchanged and retains each provider's credential format
- **THEN** the update SHALL pass

### Requirement: No shared secret references
Admission SHALL refuse a secure value that references a secret by `name`, unless it is an update that repeats the name already stored under the same key. A catalog SHALL NOT reference a secret it does not own.

#### Scenario: Reference on create
- **WHEN** a catalog is created with `secure.<provider>.name`
- **THEN** the write SHALL be refused

#### Scenario: Reference to another secret on update
- **WHEN** an update sets a secure name that differs from the stored name under that key
- **THEN** the update SHALL be refused

#### Scenario: Swapping stored names between keys
- **WHEN** an update sets a key's name to the name stored under another key of the same catalog
- **THEN** the update SHALL be refused

### Requirement: Secret-safe admission refusals
Admission refusals SHALL be `400 Bad Request` with a reason naming the failing field path. Neither the reason nor any log or metric the plugin produces SHALL contain a secure value's `create` content. Reasons MAY name catalog identifiers such as provider names, secure keys, model IDs and aliases.

#### Scenario: Invalid catalog with plaintext keys
- **WHEN** a refused create or update carries plaintext keys in `create`
- **THEN** the response body and the plugin's logs SHALL NOT contain any of them

### Requirement: Catalog admission scope
Admission SHALL review `CREATE` and `UPDATE` only. Deletes SHALL NOT be reviewed, so a catalog can be deleted while the plugin is unavailable, and writes SHALL fail closed while it is.

#### Scenario: Delete
- **WHEN** a writer deletes a catalog
- **THEN** the plugin SHALL receive no admission request

### Requirement: Catalog roles
The manifest SHALL bind these roles:
- Viewer: `aigateway:catalogreader`, the viewer set on `ModelCatalog`.
- Admin: `aigateway:catalogwriter`, the editor set on `ModelCatalog` and `get` on its `health` and `available-models` subresources.
- Editor: `aigateway:modelinvoker`, `get` on `ModelCatalog` and its `language-model`, `config`, `messages`, `chat-completions` and `responses` subresources. The `v1/models` route declares the `config` check, so the same grant covers it.

Gateway role names SHALL use lowercase letters and digits only.

#### Scenario: Viewer
- **WHEN** a Viewer or Editor gets or lists catalogs in their namespace
- **THEN** the request SHALL be allowed, and their create, update and delete requests SHALL be refused

#### Scenario: Admin
- **WHEN** an Admin creates, updates or deletes a catalog
- **THEN** authorization SHALL allow the request, subject to admission

#### Scenario: Invoker
- **WHEN** an Editor or Admin calls `language-model`, `config`, `v1/models`, `v1/messages` or `v1/chat/completions` on a catalog in their namespace
- **THEN** Grafana's declared check SHALL allow it, and a Viewer's call SHALL be refused with `403` before the plugin is called

#### Scenario: Authorized health check
- **WHEN** a caller has access to the parent and `get` on `modelcatalogs/health`
- **THEN** Grafana's declared check SHALL allow the health action regardless of the caller's org role, subject to the plugin's catalog caller and parent checks

#### Scenario: Reader or invoker without health access
- **WHEN** a caller can read the parent catalog but does not have `get` on `modelcatalogs/health`
- **THEN** Grafana SHALL return `403` before decrypting the parent's keys or calling the plugin

#### Scenario: Authorized provider listing
- **WHEN** a caller has access to the parent and `get` on `modelcatalogs/available-models`
- **THEN** Grafana's declared check SHALL allow the listing action regardless of the caller's org role, subject to the plugin's catalog caller and parent checks

#### Scenario: Reader or invoker without listing access
- **WHEN** a caller can read the parent catalog but does not have `get` on `modelcatalogs/available-models`
- **THEN** Grafana SHALL return `403` before decrypting the parent's keys or calling the plugin

### Requirement: Catalog platform requirements
Operator documentation SHALL state the minimum self-hosted Grafana version and feature toggles that store plugin kinds with secure values and register manifest roles, and that Grafana Cloud does not yet store secure values for plugin kinds.

#### Scenario: Operator reads the requirements
- **WHEN** an operator reads the Gateway requirements
- **THEN** they SHALL find the minimum version, the toggles and the Cloud limitation

### Requirement: Catalog evidence against Grafana
Roles, folderless saves, secure storage and reads, updates, refusals, secret-safe errors and the catalog routes SHALL be proven by end-to-end tests against a running Grafana with the built plugin. The shape, policy, key and merge checks SHALL also have unit tests.

#### Scenario: End-to-end suite
- **WHEN** the plugin end-to-end suite runs against the pinned Grafana image
- **THEN** it SHALL exercise each behavior in this capability through Grafana's API

### Requirement: Stored catalogs serve only their catalog routes
A stored `ModelCatalog` SHALL be discoverable and invocable only through its own catalog routes. It SHALL NOT change discovery, model selection, the operator catalog or BYOK on the namespace routes.

#### Scenario: Catalog stored next to the operator catalog
- **WHEN** a namespace holds a valid catalog
- **THEN** its namespace routes SHALL list and invoke the operator catalog exactly as without it, and the catalog's routes SHALL list and invoke only the catalog

### Requirement: Catalog management documentation
Operator documentation SHALL explain managing catalogs from the app, which roles read, write and call catalogs, and when changes take effect: catalog edits apply on the next call, while removed roles and revoked tokens can take longer because of platform caches. The catalog package guide SHALL distinguish stack catalogs from the Go catalog package.

#### Scenario: Operator reads how changes take effect
- **WHEN** an operator reads the stored catalog documentation
- **THEN** they SHALL find the catalog page, the three roles, and that catalog edits apply on the next call while role and token removals can take longer

#### Scenario: Developer reads the catalog package guide
- **WHEN** a developer reads the catalog package guide
- **THEN** it SHALL say that stack catalogs are stored `ModelCatalog` resources the Gateway serves, and link to their documentation

### Requirement: Endpoint and compatibility fields
The kind schema SHALL keep `baseURL`, `providerName` and `supportsStructuredOutputs`, so pruning cannot drop them before admission. For providers other than Vertex, admission SHALL apply the operator catalog's rules to them: `openai-compatible` requires `baseURL`, and only it may set the other two. A `baseURL` SHALL pass the operator endpoint form checks, and a custom one, other than its type's native default, SHALL be listed in `custom_endpoints`. A Vertex provider SHALL NOT set these fields.

#### Scenario: Listed Anthropic endpoint
- **WHEN** an `anthropic` provider sets a `baseURL` the list holds
- **THEN** the write SHALL be accepted

#### Scenario: Compatible provider with its fields
- **WHEN** an `openai-compatible` provider sets a listed `baseURL`, `providerName: acme` and `supportsStructuredOutputs: true`
- **THEN** the write SHALL be accepted

#### Scenario: Compatible provider without an endpoint
- **WHEN** an `openai-compatible` provider has no `baseURL`
- **THEN** the write SHALL be refused

#### Scenario: Compatibility field on a native type
- **WHEN** an `openai` provider sets `providerName` or `supportsStructuredOutputs`
- **THEN** the write SHALL be refused

#### Scenario: Endpoint with credentials or a query
- **WHEN** a `baseURL` carries userinfo, a query or a fragment
- **THEN** the write SHALL be refused, and the reason SHALL NOT echo the URL

#### Scenario: Native default endpoint
- **WHEN** an `openai` provider sets `baseURL: https://api.openai.com/v1` and the list is empty
- **THEN** the write SHALL be accepted, and the provider SHALL count as having no `baseURL`

### Requirement: Optional provider serving settings
A `ModelCatalog` provider SHALL accept optional `serveAllModels` (boolean) and `modelBlocklist` (array of backend model ID strings). An omitted or false switch SHALL mean listed models only, and an omitted or empty blocklist SHALL block no IDs. A blocklist SHALL be accepted and retained while the switch is off.

#### Scenario: Existing catalog
- **WHEN** an existing catalog omits both fields
- **THEN** it SHALL remain valid and its providers SHALL serve listed models only

#### Scenario: Prepare a blocklist before enabling
- **WHEN** a writer saves valid blocked IDs with `serveAllModels` off
- **THEN** the write SHALL be accepted and a read SHALL return those IDs without enabling unlisted models

### Requirement: Validate provider blocklists
Each `modelBlocklist` SHALL contain at most 128 distinct literal backend IDs within the public-ID bounds. For Vertex, entries SHALL use `<publisher>/<bare-model-id>` with a supported publisher. Admission SHALL reject blocked listed targets even with unlisted serving off. Bedrock SHALL use its target block key for equality and distinctness. Vertex SHALL compare within the same publisher using the resolved model ID. Other providers SHALL compare exact IDs. Refusals SHALL name the field without echoing its value or keys.

#### Scenario: Wrong field type
- **WHEN** a write supplies either setting with the wrong type
- **THEN** the catalog API SHALL refuse the write

#### Scenario: Invalid blocklist entries
- **WHEN** a blocklist has too many entries, a duplicate ID, an empty or whitespace-padded ID, a control character, or an ID exceeding the byte bound
- **THEN** admission SHALL refuse the write with `400`

#### Scenario: Conflicting primary or fallback
- **WHEN** a write would leave a blocked ID as a listed model's primary or fallback for the same provider instance
- **THEN** the write SHALL be refused with `400`, even if `serveAllModels` is off

#### Scenario: Same backend ID on another instance
- **WHEN** a listed target uses an ID blocked only by a different instance, even of the same provider type
- **THEN** the blocklist conflict check SHALL accept the write

#### Scenario: Vertex model spellings resolve to the same backend
- **WHEN** a saved Vertex provider blocks `anthropic/claude-sonnet-4-5@20250929` and a primary or fallback on that instance uses `publisher: anthropic` and `model: claude-sonnet-4-5`, or the model spellings are reversed
- **THEN** admission SHALL refuse the write with `400` even when unlisted serving is off

#### Scenario: Missing or unsupported publisher in a Vertex exclusion
- **WHEN** a saved Vertex blocklist entry is a bare model ID, uses an unsupported publisher, or does not identify one valid bare model after the publisher
- **THEN** admission SHALL refuse the blocklist entry

### Requirement: Vertex provider destination
A saved `vertex` provider SHALL require public `project` and `location` using the shared Vertex project path-segment and location DNS-label validation. These fields SHALL be reserved for Vertex. Vertex SHALL serve Claude and SHALL NOT accept `baseURL`, compatibility options, or meaningful controls that choose a credential source, token endpoint or quota project. Unrelated fields SHALL retain ordinary additive JSON handling.

#### Scenario: Invalid or overridden destination
- **WHEN** a writer omits a required destination field, sets an invalid destination or supplies a Vertex endpoint even if allowlisted for another provider
- **THEN** admission SHALL refuse the write with a field-path error that does not echo the value, without contacting the provider

#### Scenario: Known forbidden destination and credential fields survive schema pruning
- **WHEN** a writer supplies a nonempty `tokenURI`, `token_uri`, or `credentialFile` on a saved provider
- **THEN** the generated schema SHALL preserve the field for admission to refuse it without echoing its value

### Requirement: Validate new inline Vertex credentials
Vertex SHALL require a service-account credential as a JSON string with `clientEmail` and `privateKey` in `secure.<instance>.create` on creation. Admission SHALL apply existing write limits and validate new inline credentials offline. It SHALL NOT decrypt retained values, contact Google, or claim to verify remote key acceptance, IAM, model availability, quota, or billing.

#### Scenario: Save a Vertex provider
- **WHEN** a writer saves a named Vertex provider with valid public fields and a locally valid inline credential
- **THEN** the write SHALL succeed without provider requests and subsequent reads SHALL return the public fields and only the opaque name of the secure value

#### Scenario: Malformed credential or alternate credential source
- **WHEN** a writer supplies a malformed inline Vertex credential or meaningful controls such as a token URI or a credential file
- **THEN** admission SHALL refuse the write with a field-path error, without echoing credential fields, values or parser details in the response or plugin logs

### Requirement: Replace credentials on Vertex type transitions
Updating an existing provider instance into or out of type `vertex` SHALL require a new inline credential in `secure.<instance>.create`. An update that keeps the provider type SHALL retain the ordinary secure-value merge semantics. Admission SHALL NOT reinterpret a previously stored credential across a Vertex type transition.

#### Scenario: Change provider type and retain the old key
- **WHEN** a writer changes a provider's type into or out of Vertex and omits `secure` or repeats its previous secure value name
- **THEN** admission SHALL refuse the write with a field-path error

#### Scenario: Edit public fields without changing type
- **WHEN** a writer updates a Vertex provider's project or location while omitting its secure entry
- **THEN** the write SHALL retain the existing secure value without decrypting or probing it

### Requirement: Explicit publisher on saved Vertex targets
Every saved primary and fallback that references a Vertex provider SHALL specify the case-sensitive publisher `anthropic` with a bare Vertex model ID. The schema SHALL retain publisher on targets and preserve a supplied connection-level publisher for admission to refuse. Other provider targets SHALL NOT specify publisher. A model-less Vertex connection SHALL require no publisher.

#### Scenario: Vertex primary or fallback lacks a supported publisher
- **WHEN** a writer supplies a Vertex primary or fallback with the publisher missing, empty, or not exactly `anthropic`
- **THEN** admission SHALL return a fixed field-path `400` without contacting a provider

#### Scenario: Publisher is set on the connection
- **WHEN** a writer sets the provider's publisher instead of the target's
- **THEN** admission SHALL refuse the connection-level field

#### Scenario: Add the publisher to retained targets
- **WHEN** a writer updates an existing Vertex catalog to add the supported publisher and does not replace the saved credential
- **THEN** the ordinary secure-value retention rules SHALL apply

### Requirement: Listed Anthropic candidate policies
The `ModelCatalog` kind SHALL store optional `skills` and `serverFallbacks` policies on `primary` and `fallback` targets. The fields SHALL use the operator policy shapes and shared validation, including the Anthropic provider type requirement and equal policies on repeated provider-instance and backend-model destinations. Omitted policies SHALL grant nothing. Admission refusals SHALL identify the failing field without returning policy values or secure values.

#### Scenario: Both policies survive a catalog write
- **WHEN** a catalog writer configures valid policies on Anthropic primary and fallback targets
- **THEN** create and update SHALL accept the catalog and an authorized resource read SHALL return the policies on those targets

#### Scenario: Invalid policy
- **WHEN** a policy is malformed, is on a non-Anthropic target, or differs between two listed targets for the same provider instance and backend model
- **THEN** the write SHALL be refused without echoing policy or secure values

### Requirement: Server-side fallback respects the provider blocklist
A listed candidate SHALL NOT allow an explicit Anthropic server-fallback model whose backend ID exactly matches an entry in its provider instance's `modelBlocklist`. A candidate on an instance with a non-empty blocklist SHALL NOT set `serverFallbacks.allowDefault: true`, because Anthropic chooses the model. Admission and the shared stored-catalog check SHALL enforce both rules regardless of `serveAllModels`.

#### Scenario: Explicit overlap or unchecked default
- **WHEN** a primary or fallback target allows an explicitly blocked model or enables default on an instance with a non-empty blocklist
- **THEN** the catalog SHALL be refused without echoing the fallback IDs, blocked IDs or keys

#### Scenario: Different provider instance
- **WHEN** an allowed fallback model is blocked only on a different instance, or only another instance has a blocklist and the candidate allows default
- **THEN** the blocklist check SHALL accept the policy

### Requirement: Saved Bedrock provider shape
A saved Bedrock instance SHALL have an explicit lowercase AWS source `region`. A listed primary or fallback for that provider SHALL name a Bedrock foundation model or inference profile by a supported exact ID or ARN. No custom Bedrock endpoint or provider compatibility settings SHALL be allowed. `region` SHALL be reserved for Bedrock.

#### Scenario: Listed targets from a saved Bedrock instance
- **WHEN** a writer saves a valid Bedrock region and the required secure value, with no listed models or with listed model IDs or inference profiles
- **THEN** the write SHALL pass without a provider probe

#### Scenario: Invalid Bedrock shape
- **WHEN** the region is missing or malformed, the target shape is invalid, or the Bedrock provider specifies `baseURL`, `providerName`, `supportsStructuredOutputs` or `useMaxCompletionTokens`, even if a boolean is explicitly false
- **THEN** admission SHALL refuse the write without a provider probe

#### Scenario: Bedrock inventory-backed serving is not enabled
- **WHEN** a saved Bedrock provider omits `serveAllModels` or sets it to false
- **THEN** it SHALL serve only explicitly listed models, without depending on inventory

#### Scenario: Bedrock serving settings
- **WHEN** a saved Bedrock provider sets `serveAllModels` or a nonempty `modelBlocklist` valid for its instance
- **THEN** admission SHALL accept those settings without a provider probe; absent or false `serveAllModels` SHALL serve only listed models

### Requirement: Saved Bedrock credential format
A saved Bedrock credential SHALL be a JSON object encoded as the secure value string. It SHALL contain nonblank `accessKeyId` and `secretAccessKey` strings and MAY include a nonblank `sessionToken` for externally issued temporary credentials. The secure store's raw value limit SHALL apply. Credential strings SHALL NOT be trimmed or rewritten, and header-unsafe control characters SHALL be refused. No alternative credential source SHALL be accepted.

#### Scenario: Inline credential is visible to admission
- **WHEN** admission receives new inline plaintext for a Bedrock instance
- **THEN** it SHALL check the complete credential format without AWS calls and refuse malformed input with a fixed field-specific reason that contains no credential bytes

#### Scenario: Admission sees only a retained name
- **WHEN** a writer omits the Bedrock secure slot or echoes its own stored name on an otherwise valid update
- **THEN** admission SHALL NOT require plaintext or imply that it verified the kept credential's format, validity or permissions

#### Scenario: Provider changes credential format
- **WHEN** the provider at an existing name changes type into or out of Bedrock
- **THEN** admission SHALL require fresh inline `create` for that slot and SHALL NOT accept a retained value as the new type's credential

### Requirement: Bedrock target block key
A Bedrock blocklist entry SHALL be a valid saved Bedrock target spelling within the shared public-ID rule. The block key SHALL be the exact case-sensitive bare ID or the leaf of a valid foundation model, system-defined profile, or application profile ARN. Block keys are scoped to the provider instance and SHALL NOT rewrite the saved or invoked literal target.

#### Scenario: Same leaf in different spellings
- **WHEN** a blocked target appears in a bare ID or valid ARN with the same leaf, even with a different ARN kind, account or region
- **THEN** listed conflict checks and unlisted selection SHALL treat it as blocked for that instance, without needing inventory

#### Scenario: Duplicate entries or different leaf
- **WHEN** two entries on one Bedrock provider share the same exact block key
- **THEN** admission SHALL refuse the duplicate, but a case variant, proper prefix or different profile leaf SHALL NOT be treated as the same key

#### Scenario: Profile points to a blocked foundation model
- **WHEN** a profile has a different leaf from a blocked foundation model it can route to
- **THEN** the blocklist SHALL NOT infer a conflict from the profile destination

### Requirement: Catalog control of client observability opt-out

The `ModelCatalog` resource SHALL accept the optional boolean `spec.allowClientObservabilityOptOut` under its ordinary read and write permissions. When omitted, its effective value SHALL be true. The catalog editor SHALL show the effective value in a single switch editable only by catalog writers.

#### Scenario: Existing catalog without the field

- **WHEN** a reader opens a catalog that does not set the field
- **THEN** the catalog allows client observability opt-out and the editor displays an enabled setting

#### Scenario: Writer requires Gateway recording

- **WHEN** a catalog writer turns the setting off
- **THEN** the editor saves explicit false to the existing resource
- **AND** reads and subsequent catalog edits preserve false until a writer changes it
