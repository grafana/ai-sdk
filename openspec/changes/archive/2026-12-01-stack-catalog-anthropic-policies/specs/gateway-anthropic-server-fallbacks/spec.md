## MODIFIED Requirements

### Requirement: Candidate server-fallback policy configuration
Operator candidates and listed `ModelCatalog` candidates SHALL accept optional `serverFallbacks` on primaries and fallback entries. It has an allowed model ID list (`models`) and a boolean (`allowDefault`). An absent policy SHALL grant no server-side fallback. Operator YAML SHALL also treat a null policy as absent. The policy SHALL NOT appear in discovery or errors or be set through caller controls. Stack policies SHALL follow the blocklist rules of gateway-model-catalog-kind.

#### Scenario: Policy on a direct Anthropic candidate
- **WHEN** an `anthropic` primary on a provider without a blocklist declares `serverFallbacks` with `models: [claude-opus-4-8]` and `allowDefault: true`
- **THEN** configuration loading SHALL succeed, preserve the policy for that candidate only and leave discovery rows and configured candidate facts identical to the same catalog without the policy

#### Scenario: Policy is absent
- **WHEN** a candidate omits `serverFallbacks`, or an operator YAML candidate sets it to null
- **THEN** that candidate SHALL refuse every active server-side fallback

### Requirement: Gateway server-fallback support boundaries
For configured candidates, the allowlist, distinctness and exact-byte rules SHALL be intentional Gateway support boundaries because the selected account pays. Upstream Anthropic forwards non-empty chains without an allowlist. Distinctness limits a chain to the allowed model count without a new count constant. Exact-byte matching treats model IDs as opaque.

#### Scenario: Requests upstream would forward
- **WHEN** a configured candidate receives a chain that repeats an allowlisted model with different `thinking`, or names a case or whitespace variant of an allowlisted model
- **THEN** the attempt SHALL be refused before its native request, as for any disallowed chain
