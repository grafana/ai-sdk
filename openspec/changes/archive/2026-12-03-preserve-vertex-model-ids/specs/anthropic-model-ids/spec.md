## MODIFIED Requirements

### Requirement: Public Vertex model ID resolution

The `anthropic` package SHALL export `ResolveVertexModelID(modelID string) string`. Both Vertex constructors SHALL use it for generation and streaming.

Known aliases SHALL resolve to their curated Vertex IDs. This is an intentional Go extension to upstream's literal resolution. All other IDs SHALL pass through unchanged, so callers relying on the previous implicit `@latest` fallback must now supply the suffix explicitly. Direct Anthropic requests SHALL remain unchanged.

#### Scenario: Resolve known direct model ID
- **WHEN** `ResolveVertexModelID` is called with `claude-sonnet-4-5`
- **THEN** it SHALL return `claude-sonnet-4-5@20250929`

#### Scenario: Resolve undated Vertex model ID
- **WHEN** `ResolveVertexModelID` is called with `claude-sonnet-5-5`
- **THEN** it SHALL return `claude-sonnet-5-5`, because Vertex serves that model without a date suffix, and SHALL NOT append `@latest`

#### Scenario: Preserve already pinned Vertex model ID
- **WHEN** `ResolveVertexModelID` is called with `claude-sonnet-4-5@20250929`
- **THEN** it SHALL return `claude-sonnet-4-5@20250929`

#### Scenario: Resolve unknown unpinned model ID
- **WHEN** `ResolveVertexModelID` is called with `some-future-model`
- **THEN** it SHALL return `some-future-model` unchanged

#### Scenario: Preserve explicitly requested latest version
- **WHEN** `ResolveVertexModelID` is called with `some-future-model@latest`
- **THEN** it SHALL return `some-future-model@latest` unchanged
