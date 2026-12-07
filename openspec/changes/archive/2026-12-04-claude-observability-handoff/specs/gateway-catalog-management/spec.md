## ADDED Requirements

### Requirement: Optional Agent Observability handoff for Claude Code

On an eligible Claude Code Check screen, after the manual connection instructions, the app SHALL offer an optional Agent Observability preview to a signed-in account with the catalog Messages action. The app SHALL NOT add a required step, infer a successful check, or tie direct inference to capture availability.

#### Scenario: Developer opens or expands Check

- **WHEN** the Check screen opens with a saved catalog, with or without an optional model override
- **THEN** the page SHALL show one collapsed capture option after the manual instructions, and SHALL reveal setup or existing capture choices only when the developer expands it

#### Scenario: Open setup on this stack

- **WHEN** a developer chooses to open Agent Observability setup
- **THEN** the app SHALL link to the Agent Observability coding-agent setup page on the same Grafana origin and subpath, without passing catalog data, session data or credentials
- **AND** the app SHALL recommend metadata-only capture and explain what it sends before navigation

#### Scenario: Use an existing capture setup

- **WHEN** a developer opens the Already configured option
- **THEN** the app SHALL offer an explicitly optional launch command using the same catalog and local inference credential when the Claude capture plugin is already enabled in trusted user settings for the intended stack
- **AND** the command SHALL preserve the agent's model settings without an explicit override or reuse the same explicit model override from the direct launch without another selection
- **AND** before offering the command, the app SHALL explain that trusted user and managed settings and hooks are required, settings can override the endpoint, and hooks can access the launch environment
- **AND** the app SHALL NOT launch the installer, sign in again, redirect an existing destination, enable capture or override capture preferences
- **AND** the app SHALL link to setup and disable instructions owned by the relevant integration

#### Scenario: Skip or continue without capture

- **WHEN** a developer skips the handoff or Agent Observability is unavailable
- **THEN** the direct inference instructions SHALL remain usable and no local capture setting or installed hook SHALL be changed by the Gateway
- **AND** the developer SHALL be able to show the skipped handoff again without reconfiguring inference

#### Scenario: View the handoff without paired verification

- **WHEN** the app displays the handoff without verified evidence that an approved Claude Code and Agent Observability version pair delivered an instrumented session to the intended stack
- **THEN** the handoff SHALL be described as a preview, not as verified capture
- **AND** the app SHALL NOT probe for availability, install anything, manage write credentials, or send session telemetry
