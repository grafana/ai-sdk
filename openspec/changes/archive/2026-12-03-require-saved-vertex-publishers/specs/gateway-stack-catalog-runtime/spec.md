## MODIFIED Requirements

### Requirement: Qualified unlisted stack-catalog selectors
After listed lookup, selection SHALL split the selector at the first slash. For Vertex, the suffix SHALL contain a supported publisher and a bare model ID. Other providers use the literal suffix. Selection SHALL apply the public-ID bounds, require opt-in, and exclude blocked targets, comparing resolved Vertex model IDs only within their publisher. It SHALL retain the full canonical ID and use only the selected instance's account without consulting inventory.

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
- **WHEN** an unlisted `team-vertex/anthropic/claude-sonnet-4-5` is requested and `team-vertex` blocks `anthropic/claude-sonnet-4-5@20250929`
- **THEN** selection SHALL return `404 model_not_found` before constructing a candidate or contacting Google
- **AND** a different Vertex version or another instance that is not blocked SHALL remain eligible under the existing rules

#### Scenario: Missing or unsupported publisher after listed lookup
- **WHEN** an unlisted Vertex selector uses an omitted, empty, or unsupported publisher
- **THEN** return `404 model_not_found` before constructing a candidate or contacting Google

#### Scenario: Listed ID or alias takes precedence over the Vertex grammar
- **WHEN** a listed ID or alias looks like a qualified Vertex selector but does not otherwise satisfy the unlisted grammar
- **THEN** select its configured target rather than treating it as an unlisted selector

#### Scenario: Listed and unlisted selectors use the same instance
- **WHEN** an authorized client selects a listed alias and then an eligible qualified Vertex selector for that same instance
- **THEN** both calls SHALL use that instance's saved credential and pass only the bare model ID to the selected publisher's native adapter
