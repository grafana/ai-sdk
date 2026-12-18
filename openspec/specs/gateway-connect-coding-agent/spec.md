# gateway-connect-coding-agent Specification

## Purpose

Guide a Grafana user through configuring a local coding agent to use a Gateway model catalog and managing their own Gateway-issued credential.

## Requirements

### Requirement: Catalog agent setup

The Gateway app SHALL expose a Connect coding agent page marked Preview until the stock clients have been verified in the supported environments. It SHALL offer Claude Code, OpenCode, Pi, and Codex. An agent choice SHALL change only the instructions, not key scope. The page SHALL NOT run inference or claim it verified a connection.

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
- **THEN** the page SHALL offer both configurations and instruct the user to run `claude` in Gateway or inference-only setup, or `agento11y claude` in CLI mode, then check `/status` and send a prompt locally
- **AND** it SHALL offer troubleshooting for invalid credentials, missing permissions, and unknown models

### Requirement: Copy OpenCode configuration
The page SHALL offer OpenCode JSON in the native provider format for Chat Completions at the selected catalog URL plus `/v1`. The JSON SHALL reference the Gateway token through an environment variable, never include its value, and list the selected catalog's served model IDs and display names as literal data, not config substitutions. The page SHALL offer a separate copyable token export.

#### Scenario: Start with a configured catalog model

- **WHEN** a token and a selected catalog with served models are available
- **THEN** the page SHALL explain where to put the JSON and how to select a model with `/models` in OpenCode

#### Scenario: The catalog lists no configured models

- **WHEN** the selected catalog's model listing is empty
- **THEN** the page SHALL explain that there is no configured model to copy and link to manual model instructions rather than emitting a placeholder configuration

### Requirement: Copy Pi configuration

The page SHALL offer Pi JSON in the native `models.json` provider format for Chat Completions at the selected catalog URL plus `/v1`. The JSON SHALL reference `$GRAFANA_AI_GATEWAY_TOKEN`, never include the token value, and list the selected catalog's served model IDs and display names. The page SHALL offer the token as a separate copyable shell export.

#### Scenario: Start with a configured catalog model

- **WHEN** a token and a selected catalog with served models are available
- **THEN** the page SHALL explain where to merge the JSON and how to select a model in Pi

#### Scenario: The catalog lists no configured models

- **WHEN** the selected catalog's model listing is empty
- **THEN** the page SHALL link to instructions for adding a served model ID manually instead of generating a placeholder configuration
- **AND** if a token is available, the page SHALL still offer its shell export

### Requirement: Cloud coding-agent usage tracking recipes

The page SHALL default to Gateway recording for Grafana Cloud where Agent Observability is enabled, and SHALL offer agento11y CLI recording only for supported agent pairs and catalogs that allow client observability opt-out. It SHALL NOT run inference or claim it verified telemetry delivery.

#### Scenario: Gateway recording

- **WHEN** the page knows the Agent Observability app is enabled on a Cloud stack and can generate a recipe for the selected agent and catalog
- **THEN** the default recipe SHALL include `X-Grafana-Coding-Agent-Capture: gateway` in the agent's native configuration
- **AND** Pi SHALL also receive `X-Grafana-Coding-Agent: pi`, `compat.sendSessionAffinityHeaders: true`, and `compat.sessionAffinityFormat: "openai-nosession"`
- **AND** Codex SHALL also receive `X-Grafana-Coding-Agent: codex`
- **AND** the page SHALL say no installation is needed and warn that any installed capture must be disabled to avoid recording twice

#### Scenario: Client recording is permitted

- **WHEN** Cloud usage tracking is available, the supported agent pair has a generated recipe for the selected catalog, and `spec.allowClientObservabilityOptOut` is absent or true
- **THEN** the page SHALL offer agento11y CLI mode
- **AND** when selected, the recipe SHALL instead include `X-Grafana-Coding-Agent-Capture: cli`, keep the same Gateway URL, models, and key, and explain the same-stack CLI setup, login, and agent-specific launcher
- **AND** the page SHALL NOT accept or handle a Sigil token

#### Scenario: Client recording is not permitted

- **WHEN** the selected catalog has `spec.allowClientObservabilityOptOut` set to false or the selected agent pair does not support CLI recording
- **THEN** the page SHALL offer only Gateway recording where usage tracking is available

#### Scenario: User changes agent or catalog

- **WHEN** the user switches agent or catalog
- **THEN** the page SHALL reset the recording selection to the default without changing the credential

#### Scenario: Usage tracking is unavailable

- **WHEN** the stack is self-hosted or the Agent Observability app is not confirmed enabled within the initial check
- **THEN** the page SHALL show no usage tracking modes and SHALL omit the tracking headers and agent-specific additions for that visit
- **AND** the existing manual model paths SHALL remain unchanged when an agent cannot generate a recipe

### Requirement: Snapshot served models

The page SHALL export every entry from the selected catalog's Anthropic `GET /v1/models` listing for OpenCode and Pi, including fixed models, aliases, and discovered models returned by the listing. For Codex, the page SHALL offer those same entries in the default model selector and export only the selected ID. It SHALL request all pages with the signed-in user's session and keep the ordering stable. The listing SHALL NOT use the setup token or run inference.

#### Scenario: Listing pending

- **WHEN** the page has not finished loading the selected catalog's listing for OpenCode, Pi, or Codex
- **THEN** it SHALL show a loading placeholder and SHALL NOT offer the configuration

#### Scenario: Listing fails

- **WHEN** a page of the selected catalog's listing fails
- **THEN** the page SHALL show a short error and offer retry from the first page, without offering partial or stale configuration

### Requirement: Copy Codex configuration

The page SHALL offer a Codex provider for Responses at the selected catalog URL plus `/v1`. The TOML SHALL reference the shared Gateway token environment variable and never include its value. The token SHALL be offered as a separate shell export.

#### Scenario: Default model selection

- **WHEN** a token and a selected catalog with served models are available
- **THEN** the page SHALL offer one default model selector, initialized to the first listed model from that catalog
- **AND** choosing a different served model SHALL change only the TOML `model` value
- **AND** the page SHALL explain where to merge the TOML and how to start Codex, including the agento11y launcher and hook trust step in CLI mode

#### Scenario: The catalog lists no served models

- **WHEN** the selected catalog's model listing is empty
- **THEN** the page SHALL link to manual model instructions instead of generating placeholder TOML
- **AND** if a token is available, the page SHALL still offer its shell export
