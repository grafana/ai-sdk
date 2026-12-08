## ADDED Requirements

### Requirement: Sigil judge catalog calls skip customer recording

The Cloud host MAY identify a service credential dedicated to Sigil judges. For stack catalog calls whose verified direct caller matches that identity, the Gateway SHALL skip customer discovery and recording before acquiring any signal bindings. Operator observation and catalog execution SHALL retain their existing behavior.

#### Scenario: Interactive judge and background worker
- **WHEN** the configured judge service invokes a stack catalog for a verified user or as itself
- **THEN** the call uses the catalog's model and credentials, including when customer exporters are already active
- **AND** the call contributes no customer generation, trace or metric

#### Scenario: Another service calls the same catalog
- **WHEN** another direct caller invokes the same catalog for the same user
- **THEN** normal customer recording policy applies
