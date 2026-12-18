## MODIFIED Requirements

### Requirement: Versioned Anthropic web-tool request projection

Anthropic SHALL accept anthropic.web_search_20260318 and anthropic.web_fetch_20260318 through the existing web-version conversion path. Every accepted web tool SHALL emit matching dated native type and fixed web_search/web_fetch name in generate and stream. Only declared camelCase args SHALL project to snake_case fields.

#### Scenario: Every supported dated web variant
- **WHEN** a request retains a supported web search/fetch tool with valid arguments after any JSON-tool fallback selection
- **THEN** exactly that versioned native type and its declared fields SHALL appear in the request body, together with the specified version-specific beta if any

#### Scenario: Fetch 20260318 optional fields
- **WHEN** `anthropic.web_fetch_20260318` has `useCache: false`, `responseInclusion: "excluded"`, citations and other valid fetch fields
- **THEN** the native request SHALL include `use_cache: false`, `response_inclusion: "excluded"`, the projected citations and other fields, and SHALL NOT add a beta for that web version

#### Scenario: Search 20260318 optional fields
- **WHEN** `anthropic.web_search_20260318` has `responseInclusion: "full"`, a valid approximate user location and other search fields
- **THEN** the native request SHALL include `response_inclusion: "full"`, the projected location and other fields, and SHALL NOT add a beta for that web version

#### Scenario: Version-specific fields are not forwarded to older variants
- **WHEN** `useCache` or `responseInclusion` is present on an older web variant that does not declare that field
- **THEN** that field SHALL be omitted from the resulting request, preserving the version's own beta rule

#### Scenario: Explicit values and nested extension fields
- **WHEN** a supported web tool supplies explicit zero limits, empty domain lists, or `citations.enabled: false`, where declared
- **THEN** those explicit values SHALL be preserved in the native declaration and unknown nested fields SHALL be stripped
