## ADDED Requirements

### Requirement: Coding-agent account-name attribution boundary

Customer usage attribution from the `coding-agent-<uid>` name SHALL be best-effort account-name attribution, not an authentication, issuance or human-identity claim. It SHALL NOT change access checks or key management.

#### Scenario: Admin-created matching name

- **WHEN** a stack service-account admin creates or renames a service account to a matching name
- **THEN** the resulting attribution does not prove the Gateway issued the key or that the named user used it
