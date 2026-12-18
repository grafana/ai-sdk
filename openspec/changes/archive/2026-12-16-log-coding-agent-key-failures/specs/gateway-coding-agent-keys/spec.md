## MODIFIED Requirements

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
