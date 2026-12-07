## MODIFIED Requirements

### Requirement: Vertex writer inventory uses observed Claude identifiers
The named writer inventory action SHALL use only the checked parent's saved credential and the same fixed token and publisher listing endpoints as health. It SHALL return only valid model IDs from observed Anthropic publisher rows, without a model allowlist or location filter. It SHALL NOT invoke a model, count tokens, or check project entitlement. The action SHALL NOT consult or populate the discovery cache.

#### Scenario: Saved provider serves listed models only
- **WHEN** a writer opens a saved Vertex picker without opting into unlisted serving
- **THEN** the named account's live listing SHALL still be available behind the existing writer permissions and listing limits

#### Scenario: Publisher inventory is incomplete
- **WHEN** a publisher row is malformed or cannot be safely returned, or traversal stops without exhausting available pages after a valid response
- **THEN** the writer inventory SHALL return `partial` with only the safe IDs observed within the budget
- **AND** it SHALL NOT use static examples or fabricate invocation versions

#### Scenario: Empty publisher page
- **WHEN** a valid response contains no rows and no continuation, and no prior rows or pages were omitted
- **THEN** inventory SHALL return `ok` and an empty array without implying that invocation is unavailable

#### Scenario: Publisher returns an unfamiliar model
- **WHEN** a usable Anthropic publisher row contains a valid model segment
- **THEN** writer inventory SHALL offer its ID even if the Gateway has no model or location mapping
- **AND** it SHALL use the shared Vertex ID resolver, canonicalizing known aliases and preserving other IDs literally
- **AND** the result SHALL NOT imply regional availability or project entitlement
