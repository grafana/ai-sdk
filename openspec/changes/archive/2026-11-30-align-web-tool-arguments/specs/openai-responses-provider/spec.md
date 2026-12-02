## ADDED Requirements

### Requirement: Validate OpenAI web-search tool arguments before a request

The provider SHALL validate known optional arguments for `openai.web_search` and `openai.web_search_preview` before HTTP. Known present null, incorrect types, or invalid enum values SHALL cause request preparation to fail in both generate and stream. Omitted fields SHALL stay omitted. Unknown top-level and nested fields SHALL be stripped without warnings.

#### Scenario: Empty search filters and explicit false

- **WHEN** a declaration supplies an empty `filters` object, an empty domain list, or `externalWebAccess: false` for `openai.web_search`
- **THEN** the corresponding empty object, empty array, or false SHALL appear in the native declaration

#### Scenario: Preview ignores search-only options

- **WHEN** a declaration supplies `filters` or `externalWebAccess` for `openai.web_search_preview`
- **THEN** those keys SHALL be ignored without validation or warnings

#### Scenario: Invalid known web-search arguments

- **WHEN** a declaration supplies null or a wrong type for a known argument, including a domain list, its elements, or a user location member, or supplies an unrecognized search context size or location type
- **THEN** request preparation SHALL fail without invoking the transport
