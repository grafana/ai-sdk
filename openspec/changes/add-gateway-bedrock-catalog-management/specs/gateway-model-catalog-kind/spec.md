## MODIFIED Requirements

### Requirement: Saved Bedrock provider shape
A saved Bedrock instance SHALL have an explicit lowercase AWS source `region`. A listed primary or fallback for that provider SHALL name a Bedrock foundation model or inference profile by a supported exact ID or ARN. No custom Bedrock endpoint or provider compatibility settings SHALL be allowed. `region` SHALL be reserved for Bedrock.

#### Scenario: Listed targets from a saved Bedrock instance
- **WHEN** a writer saves a valid Bedrock region and the required secure value, with no listed models or with listed model IDs or inference profiles
- **THEN** the write SHALL pass without a provider probe

#### Scenario: Invalid Bedrock shape
- **WHEN** the region is missing or malformed, the target shape is invalid, or the Bedrock provider specifies `baseURL`, `providerName` or `supportsStructuredOutputs`
- **THEN** admission SHALL refuse the write without a provider probe

#### Scenario: Bedrock inventory-backed serving is not enabled
- **WHEN** a saved Bedrock provider omits `serveAllModels` or sets it to false
- **THEN** it SHALL serve only explicitly listed models, without depending on inventory

#### Scenario: Bedrock serving settings
- **WHEN** a saved Bedrock provider sets `serveAllModels` or a nonempty `modelBlocklist` valid for its instance
- **THEN** admission SHALL accept those settings without a provider probe; absent or false `serveAllModels` SHALL serve only listed models

### Requirement: Validate provider blocklists
`modelBlocklist` SHALL contain at most 128 distinct exact case-sensitive IDs that meet the shared public model-ID grammar and 320-byte bound. Admission SHALL refuse invalid fields or a block on a listed primary or fallback for that instance even when the switch is off. Bedrock SHALL use its target block key for equality and distinctness. Refusals SHALL identify the field without echoing the blocked ID or keys.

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

## ADDED Requirements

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
