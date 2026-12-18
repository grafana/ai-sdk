## MODIFIED Requirements

### Requirement: Candidate skills policy configuration
A configured candidate (route `primary` or `fallback` entry) in the operator catalog or a listed `ModelCatalog` route SHALL accept an optional `skills.allow` list of entries, each with `type` (`anthropic` or `custom`), `skillId` and optional `versions`. An absent policy SHALL admit no skill. The policy SHALL apply to that candidate alone and SHALL NOT appear in discovery, errors or inference responses. It SHALL NOT be supplied through caller controls.

#### Scenario: Policy on a direct Anthropic candidate
- **WHEN** an `anthropic` primary declares `skills.allow: [{type: anthropic, skillId: pptx}]`
- **THEN** configuration SHALL load, keep the policy for that candidate only, and leave discovery rows unchanged

#### Scenario: Custom skill entry
- **WHEN** a policy lists `{type: custom, skillId: skill_01X}`
- **THEN** it SHALL match a request custom skill whose `providerReference.anthropic` resolves to `skill_01X`

#### Scenario: Policy is absent
- **WHEN** a candidate omits `skills`
- **THEN** that candidate SHALL refuse every non-empty container skills list

### Requirement: Operator-account skill scoping
Custom skills on operator-catalog candidates SHALL be treated as operator-owned resources shared with every caller of the allowing candidate. The Gateway SHALL NOT offer per-tenant or per-namespace skill scoping for an operator-catalog candidate. Documentation SHALL state that listed custom skills are shared by all callers of that candidate, that skill-generated files remain in the operator's account, and that configured models refuse caller container IDs, so container reuse needs BYOK.

#### Scenario: Two tenants call one candidate
- **WHEN** callers from different namespaces call an operator-catalog candidate that allows a custom skill
- **THEN** both SHALL be admitted under the same policy, and neither SHALL be able to select an unlisted skill

## ADDED Requirements

### Requirement: Stack-account skill scoping
Stack-catalog custom skill IDs SHALL resolve only under the selected candidate's provider account. The Gateway SHALL NOT use an operator key or look up a Gateway resource to resolve a skill reference. Documentation SHALL state that a grant shares the skill with all callers who can invoke the candidate, subject to the saved account's workspace permissions.

#### Scenario: Skill available only with a different key
- **WHEN** a listed stack candidate allows a custom skill ID but its saved provider key has no access to that skill
- **THEN** the Gateway SHALL NOT try another key to access that skill on that candidate's attempt
