# Spec Delta

## MODIFIED Requirements

### Requirement: ModelCatalog resource
The Gateway's API group SHALL serve a namespaced `ModelCatalog` kind in version `v1alpha1` that is not folder-scoped. Its `spec` SHALL describe providers, models, aliases, primaries and fallbacks with the same field names as the operator catalog document, without `apiKeyEnv`. It SHALL NOT contain Bedrock credential fields.

#### Scenario: Catalog saved without a folder
- **WHEN** a writer creates a `ModelCatalog` without a folder annotation
- **THEN** it SHALL be stored in the request namespace

#### Scenario: Catalog with a folder annotation
- **WHEN** a writer creates a `ModelCatalog` that names a folder
- **THEN** the platform SHALL refuse it

#### Scenario: Operator catalog document as a spec
- **WHEN** a valid operator catalog document without `apiKeyEnv` uses only fields supported by a stack catalog, its custom endpoints are listed, and each provider has the required secure value
- **THEN** the catalog SHALL be accepted

### Requirement: Stack catalog provider policy
Admission SHALL accept only provider types `anthropic`, `bedrock`, `openai` and `openai-compatible`, and provider names that are DNS labels: 1 to 63 lowercase ASCII letters, digits or `-`, starting and ending with a letter or digit.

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
Each provider's credential SHALL be a secure value whose key is the provider name. For Bedrock that value SHALL be a single SigV4 bundle. After an operation, the resource's secure keys and its providers SHALL match one to one. Reads SHALL return only secure value names, never the credential or its component fields.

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

## ADDED Requirements

### Requirement: Saved Bedrock provider shape
A saved Bedrock instance SHALL have an explicit lowercase AWS source `region`. A listed primary or fallback for that provider SHALL name a Bedrock foundation model or inference profile by a supported exact ID or ARN. No custom Bedrock endpoint or provider compatibility settings SHALL be allowed. `region` SHALL be reserved for Bedrock.

#### Scenario: Listed targets from a saved Bedrock instance
- **WHEN** a writer saves a valid Bedrock region and the required secure value, with no listed models or with listed model IDs or inference profiles
- **THEN** the write SHALL pass without a provider probe

#### Scenario: Invalid Bedrock shape
- **WHEN** the region is missing or malformed, the target shape is invalid, or the Bedrock provider specifies `baseURL`, `providerName` or `supportsStructuredOutputs`
- **THEN** admission SHALL refuse the write without a provider probe

#### Scenario: Bedrock inventory-backed serving is not enabled
- **WHEN** a saved Bedrock provider sets `serveAllModels` to true or a nonempty `modelBlocklist`
- **THEN** admission SHALL refuse the write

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
