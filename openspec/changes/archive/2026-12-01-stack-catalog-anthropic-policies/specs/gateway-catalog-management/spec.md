## ADDED Requirements

### Requirement: Preserve API-managed candidate policies
The catalog page SHALL leave editing `skills` and `serverFallbacks` to the API. It SHALL preserve those fields on retained targets through page saves and SHALL NOT retarget a policy-bearing entry to a different provider or backend model. Writers MAY still remove a target where the page permits it.

#### Scenario: Save a model with stored policies
- **WHEN** a writer edits a model's display fields or public ID, or changes the order of its fallbacks
- **THEN** the saved spec SHALL carry the existing policies unchanged on each retained target

#### Scenario: Retargeting would move a grant
- **WHEN** a target has an API-set policy
- **THEN** the page SHALL leave changes to that entry's provider and backend model to the API rather than silently dropping or transferring the policy
