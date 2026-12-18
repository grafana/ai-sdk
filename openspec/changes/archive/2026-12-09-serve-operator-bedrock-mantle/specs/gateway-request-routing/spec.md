## MODIFIED Requirements

### Requirement: Provider slug identity
A candidate's provider slug SHALL be the `provider` value that configured discovery and `gateway.routing` report for it, meaning the provider type or the configured compatible provider name. For BYOK, it SHALL be the selector's provider prefix. Provider instance names SHALL NOT act as slugs. The `gateway.execution` overview SHALL also report the slug, except that Mantle attempts SHALL use `bedrock-mantle.responses`.

#### Scenario: Instance name is not a slug
- **WHEN** `only` names a configured provider instance rather than its provider
- **THEN** that instance's candidates SHALL be excluded unless their provider slug also matches

#### Scenario: Mantle routing slug differs from execution attribution
- **WHEN** an authorized request selects a Mantle candidate through `only: ["bedrock-mantle"]`
- **THEN** the routing summary SHALL report `bedrock-mantle` and the execution attempt SHALL report `bedrock-mantle.responses`
