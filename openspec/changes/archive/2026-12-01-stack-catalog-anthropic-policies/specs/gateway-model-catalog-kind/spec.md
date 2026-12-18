## ADDED Requirements

### Requirement: Listed Anthropic candidate policies
The `ModelCatalog` kind SHALL store optional `skills` and `serverFallbacks` policies on `primary` and `fallback` targets. The fields SHALL use the operator policy shapes and shared validation, including the Anthropic provider type requirement and equal policies on repeated provider-instance and backend-model destinations. Omitted policies SHALL grant nothing. Admission refusals SHALL identify the failing field without returning policy values or secure values.

#### Scenario: Both policies survive a catalog write
- **WHEN** a catalog writer configures valid policies on Anthropic primary and fallback targets
- **THEN** create and update SHALL accept the catalog and an authorized resource read SHALL return the policies on those targets

#### Scenario: Invalid policy
- **WHEN** a policy is malformed, is on a non-Anthropic target, or differs between two listed targets for the same provider instance and backend model
- **THEN** the write SHALL be refused without echoing policy or secure values

### Requirement: Server-side fallback respects the provider blocklist
A listed candidate SHALL NOT allow an explicit Anthropic server-fallback model whose backend ID exactly matches an entry in its provider instance's `modelBlocklist`. A candidate on an instance with a non-empty blocklist SHALL NOT set `serverFallbacks.allowDefault: true`, because Anthropic chooses the model. Admission and the shared stored-catalog check SHALL enforce both rules regardless of `serveAllModels`.

#### Scenario: Explicit overlap or unchecked default
- **WHEN** a primary or fallback target allows an explicitly blocked model or enables default on an instance with a non-empty blocklist
- **THEN** the catalog SHALL be refused without echoing the fallback IDs, blocked IDs or keys

#### Scenario: Different provider instance
- **WHEN** an allowed fallback model is blocked only on a different instance, or only another instance has a blocklist and the candidate allows default
- **THEN** the blocklist check SHALL accept the policy
