## MODIFIED Requirements

### Requirement: Least-privilege issuance and rotation

The Gateway SHALL require basic role None and only the model invoker and Gateway app-access roles, including when checking hidden assignments. On create it SHALL add missing roles without removals and delete existing tokens before minting a non-expiring replacement. POST SHALL return the token once with 201 and `Cache-Control: no-store`. The Gateway SHALL NOT store or log the token and SHALL audit successful creation.

#### Scenario: Required role assignments are missing

- **WHEN** key creation needs to add one or more roles
- **THEN** the Gateway SHALL look up all missing roles by exact name in the issuing Grafana instance's role list, including hidden roles, before assigning any role
- **AND** it SHALL assign the roles using the returned UIDs, without reusing a role list from another operation

#### Scenario: A required role cannot be resolved

- **WHEN** the role list does not include a UID for a missing required role
- **THEN** the Gateway SHALL return `502 grafana_error` and log the role UID resolution step without changing any role assignment or token

#### Scenario: Required roles are already assigned

- **WHEN** an account already has both required roles
- **THEN** the Gateway SHALL NOT fetch the Grafana role list to resolve role UIDs

#### Scenario: Rotation

- **WHEN** an authorized user successfully creates a key
- **THEN** the response SHALL contain the new credential as `{"token":"…"}` and previously listed tokens SHALL no longer work

#### Scenario: Disabled account retains existing keys

- **WHEN** the caller requests creation for a disabled service account
- **THEN** the Gateway SHALL return 409 `account_unusable` without changing any role assignment or token
- **AND** view and revoke SHALL remain available if the account otherwise meets the requirements

#### Scenario: Overlapping creates

- **WHEN** concurrent creates leave multiple tokens
- **THEN** GET SHALL show the newest unexpired, non-revoked token's metadata and the next successful create or revoke SHALL remove the old tokens
