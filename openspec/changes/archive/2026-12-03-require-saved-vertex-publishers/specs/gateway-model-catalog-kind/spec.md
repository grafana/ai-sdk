## ADDED Requirements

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

## MODIFIED Requirements

### Requirement: Validate provider blocklists
Each `modelBlocklist` SHALL contain at most 128 distinct literal backend IDs within the public-ID bounds. For Vertex, entries SHALL use `<publisher>/<bare-model-id>` with a supported publisher. Admission SHALL reject blocked listed targets even with unlisted serving off. Compare exact IDs for other providers; for Vertex, compare within the same publisher using the resolved model ID. Refusals SHALL name the field without echoing its value or keys.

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
