# gateway-coding-agent-keys Specification

## Purpose

Let a signed-in catalog invoker issue, view, rotate and revoke their own Grafana credential for coding agents without an administrator.

## Requirements

### Requirement: Own coding-agent key

The Gateway SHALL expose GET, POST and DELETE on `/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/{namespace}/coding-agent-keys`. Grafana SHALL check catalog invoke permission before the route runs. The Gateway SHALL only accept a verified user whose identity covers the namespace. It SHALL derive the service account name `coding-agent-<user UID>` within the issuing stack and organization, without accepting an owner, account or token ID from the caller.

#### Scenario: No key or existing key

- **WHEN** an authorized user views their key
- **THEN** GET SHALL return 200 with `{"key":null}` if there is no unexpired, non-revoked token, or a key object with `createdAt` and nullable `lastUsedAt` timestamps
- **AND** the result SHALL NOT expose a token secret or imply that the credential can currently invoke the Gateway

#### Scenario: Refused caller

- **WHEN** the caller lacks catalog invoke permission or is not a verified user
- **THEN** the request SHALL be refused before issuer work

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

### Requirement: Key revocation

DELETE SHALL remove all tokens on the caller's account and return 204 even if none exist. The Gateway SHALL audit each successful revoke and SHALL NOT delete the account.

#### Scenario: Revoking twice

- **WHEN** the caller successfully revokes their key and then repeats the request
- **THEN** both requests SHALL return 204 and the service account SHALL remain

### Requirement: Issuer availability and errors

Self-hosted issuance SHALL use the plugin's managed service account and refuse other organizations. Cloud issuance SHALL use the HTTPS stack URL obtained from Grafana.com and a credential exchanged from the Gateway's access policy for that namespace. Gateway error responses SHALL be JSON `{code,message}`: 403 `permission_denied`, 409 `account_unusable`, 501 `unsupported`, or 502 `grafana_error`. Grafana's own refusal response is independent of this contract.

#### Scenario: Issuance is not configured or not supported

- **WHEN** an authorized user calls an environment without issuer configuration or in Grafana OSS, or Grafana reports that the account role lookup is unlicensed
- **THEN** the Gateway SHALL return 501 `unsupported` and issue no token

#### Scenario: Deployment uses an in-cluster lookup proxy

- **WHEN** the Gateway deployment configures an in-cluster HTTP proxy as the Grafana.com API root
- **THEN** the Gateway SHALL accept the root as it would an HTTPS root, without relaxing the HTTPS requirement for the discovered stack URL

#### Scenario: Cloud issuer cannot initialize

- **WHEN** the Cloud Gateway cannot initialize the issuer at startup because of its configuration
- **THEN** it SHALL log one warning with a reason category and no configuration values

#### Scenario: A key operation fails

- **WHEN** a verified user's view, create or revoke operation fails
- **THEN** the Gateway SHALL emit one warning with the operation, a fixed failure step, the verified user actor, the namespace, the returned HTTP status
- **AND** it SHALL include the numeric upstream status for a Grafana API error that exposes a status or a non-200 Grafana.com lookup response
- **AND** the warning SHALL NOT include upstream error text, response bodies or credentials

### Requirement: Coding-agent account-name attribution boundary

Customer usage attribution from the `coding-agent-<uid>` name SHALL be best-effort account-name attribution, not an authentication, issuance or human-identity claim. It SHALL NOT change access checks or key management.

#### Scenario: Admin-created matching name

- **WHEN** a stack service-account admin creates or renames a service account to a matching name
- **THEN** the resulting attribution does not prove the Gateway issued the key or that the named user used it
