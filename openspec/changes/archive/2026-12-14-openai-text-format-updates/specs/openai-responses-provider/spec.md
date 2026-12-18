## ADDED Requirements

### Requirement: OpenAI stable and positioned text formats

The provider SHALL accept request-level textFormat and system-message textFormatUpdate as text or json_schema formats. JSON schema formats SHALL require a valid 1–64 character alphanumeric, underscore or hyphen name and an object schema, preserve optional strict and description, and normalize the schema as upstream does. The request override SHALL take precedence over ResponseFormat without changing core output validation.

#### Scenario: Stable initial schema with current validation
- **WHEN** a caller supplies an initial textFormat and a different current output schema
- **THEN** the wire uses the initial format and the core validates output against the current schema

#### Scenario: Positioned and combined updates
- **WHEN** an empty system message supplies textFormatUpdate, optionally with reasoningEffortUpdate
- **THEN** one configuration_update is emitted at that position, carrying only the supplied blocks
- **AND** a text-only update preserves the effective reasoning effort for sampling validation

#### Scenario: Unsupported or adjacent updates
- **WHEN** a format update has non-empty content, an unsupported model/configuration, or becomes adjacent to another configuration update
- **THEN** conversion fails before an HTTP request is sent

### Requirement: OpenAI prompt cache comparison diagnostics

The provider SHALL map promptCacheOptions.comparisonResponseId to comparison_response_id and expose valid prompt_cache_diagnostics under promptCacheDiagnostics in the active provider metadata namespace for generation and completed/incomplete streams. Diagnostic field names SHALL remain snake_case and unknown fields SHALL be stripped. Null or absent diagnostics SHALL be omitted.

#### Scenario: Comparison response
- **WHEN** a request sets a comparison response ID and the response contains cache diagnostics
- **THEN** the request uses comparison_response_id and metadata retains type, reason, cache_missed_tokens and comparison_reusable_tokens with their original presence/null semantics
