## ADDED Requirements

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

## MODIFIED Requirements

### Requirement: ModelCatalog resource
The Gateway's API group SHALL serve a namespaced `ModelCatalog` kind in version `v1alpha1` that is not folder-scoped. Its `spec` SHALL describe providers, models, aliases, primaries and fallbacks with the same field names as the operator catalog document, without `apiKeyEnv`.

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
Admission SHALL accept only provider types `anthropic`, `openai`, `openai-compatible` and `vertex`, and provider names that are DNS labels: 1 to 63 lowercase ASCII letters, digits or `-`, starting and ending with a letter or digit.

#### Scenario: Compatible provider type
- **WHEN** a catalog provider has type `openai-compatible` with a listed `baseURL`
- **THEN** the write SHALL be accepted

#### Scenario: Unknown provider type
- **WHEN** a catalog provider has an unknown type
- **THEN** the write SHALL be refused

#### Scenario: Provider name outside the pattern
- **WHEN** a provider name contains an uppercase letter, `.`, `_`, `/` or a space, or exceeds 63 characters
- **THEN** the write SHALL be refused

### Requirement: One secure value per provider
Each provider's credential SHALL be a secure value whose key is the provider name. After an operation, the resource's secure keys and its providers SHALL match one to one. In catalog responses, secure values SHALL contain only their names, never credential material.

#### Scenario: Key created inline
- **WHEN** a writer creates a catalog with `secure.<provider>.create`
- **THEN** the platform SHALL store a secret, and reads of the catalog SHALL return only `secure.<provider>.name`

#### Scenario: Provider without a key
- **WHEN** a provider has no secure value after the operation
- **THEN** the write SHALL be refused

#### Scenario: Key without a provider
- **WHEN** a secure key names no provider
- **THEN** the write SHALL be refused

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

### Requirement: Validate provider blocklists
Each `modelBlocklist` SHALL contain at most 128 distinct literal backend IDs meeting the shared public-ID grammar and 320-byte bound. Admission SHALL reject invalid settings or exact, case-sensitive matches on that instance’s listed primary or fallback targets, even with unlisted serving off. For Vertex only, it SHALL also reject exact matches after applying the existing Vertex model-ID resolver to both IDs. Refusals SHALL identify the field without echoing the ID or keys.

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
- **WHEN** a saved Vertex provider blocks `claude-sonnet-4-5@20250929` and a primary or fallback on that instance targets `claude-sonnet-4-5`, or the spellings are reversed
- **THEN** admission SHALL refuse the write with `400` even when unlisted serving is off
