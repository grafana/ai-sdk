# gateway-connect-coding-agent Specification

## Purpose

Guide a Grafana user through configuring a local coding agent to use a Gateway model catalog and managing their own Gateway-issued credential.

## Requirements

### Requirement: Catalog agent setup

The Gateway app SHALL expose a Connect coding agent page marked Preview until the stock clients have been verified in the supported environments. It SHALL offer Claude Code, OpenCode, and Pi and mark the other planned agents as unavailable. An agent choice SHALL change only the instructions, not key scope. The page SHALL NOT run inference or claim it verified a connection.

#### Scenario: User selects a catalog

- **WHEN** a catalog invoker with catalog read access opens the page
- **THEN** the page SHALL offer the stack's catalogs and use the selected catalog for the configuration

#### Scenario: User cannot invoke catalogs

- **WHEN** the signed-in user lacks catalog invoke access or the key API refuses them with 403
- **THEN** the page SHALL explain that the user can ask an administrator for the Editor basic role or, where assignable, the Model invoker role, and SHALL NOT allow setup to continue

### Requirement: One key and a manual path

Where key management is supported, the page SHALL show whether a key exists and, if so, its creation and last-used dates and a revoke action. It SHALL offer creation or replacement using the signed-in user's key API, or accept an existing token for local setup. It SHALL keep both issued and supplied secrets only in component state.

#### Scenario: Create or replace a key

- **WHEN** the user selects a catalog and creates a key
- **THEN** the page SHALL show the returned token with a copy action and a warning that the token will not be shown again
- **AND** the page SHALL explain that the key works with every catalog the user can invoke
- **AND** it SHALL hide the replacement action and warning just after issuance, including during and after the automatic metadata refresh
- **AND** if a key already exists on a new page load or after the user explicitly refreshes key status, the action SHALL be labeled as replacing it and the page SHALL warn before the action that the old key stops working immediately and a failed replacement may leave no key

#### Scenario: Revoke a key

- **WHEN** the user confirms revocation
- **THEN** the page SHALL revoke the user's issued key and, on success, remove it from the page and stop offering configuration containing it

#### Scenario: Key issuance unavailable

- **WHEN** the key API returns 501 unsupported
- **THEN** the page SHALL hide Your key and offer only a service account token field with guidance on the required access
- **AND** the page SHALL link to service-account creation only for users who have that permission; for others it SHALL advise asking a Grafana administrator for a token
- **AND** the configuration and troubleshooting instructions SHALL refer to the supplied credential as a token

#### Scenario: Checking key status

- **WHEN** the initial key status request has not completed
- **THEN** the credential step SHALL show a loading placeholder instead of offering credential actions

### Requirement: Copy personal Claude Code configuration

The page SHALL offer copyable shell exports and a `~/.claude/settings.json` environment block. Both SHALL contain the catalog base URL without a trailing slash as `ANTHROPIC_BASE_URL`, the token as `ANTHROPIC_AUTH_TOKEN`, an empty `ANTHROPIC_API_KEY`, and `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY` set to `1`. The instructions SHALL exclude project settings and explain how to undo the configuration.

#### Scenario: Start with the copied configuration

- **WHEN** a token and catalog are available
- **THEN** the page SHALL offer both configurations and instruct the user to run `claude`, check `/status`, and send a prompt locally
- **AND** it SHALL offer troubleshooting for invalid credentials, missing permissions, and unknown models

### Requirement: Copy OpenCode configuration

The page SHALL offer OpenCode JSON in the native provider format for Chat Completions at the selected catalog URL plus `/v1`. The JSON SHALL reference the Gateway token through an environment variable, never include its value, and list the selected catalog's configured model IDs and display names as literal data, not config substitutions. The page SHALL offer a separate copyable token export.

#### Scenario: Start with a configured catalog model

- **WHEN** a token and a selected catalog with configured models are available
- **THEN** the page SHALL explain where to put the JSON and how to select a model with `/models` in OpenCode

#### Scenario: The catalog lists no configured models

- **WHEN** the selected catalog has no configured model entries
- **THEN** the page SHALL explain that there is no configured model to copy and link to manual model instructions rather than emitting a placeholder configuration

### Requirement: Copy Pi configuration

The page SHALL offer Pi JSON in the native `models.json` provider format for Chat Completions at the selected catalog URL plus `/v1`. The JSON SHALL reference `$GRAFANA_AI_GATEWAY_TOKEN`, never include the token value, and list the selected catalog's configured model IDs and display names. The page SHALL offer the token as a separate copyable shell export.

#### Scenario: Start with a configured catalog model

- **WHEN** a token and a selected catalog with configured models are available
- **THEN** the page SHALL explain where to merge the JSON and how to select a model in Pi

#### Scenario: The catalog lists no configured models

- **WHEN** the selected catalog has no configured model entries
- **THEN** the page SHALL link to instructions for adding a served model ID manually instead of generating a placeholder configuration
- **AND** if a token is available, the page SHALL still offer its shell export
