## MODIFIED Requirements

### Requirement: Preview a Claude Code connection to a saved catalog
The coding-agent page SHALL offer a Claude Code setup preview for a selected
saved catalog and public model after Grafana authorizes discovery. The
preview SHALL NOT issue, read, prompt for, store, or copy a credential. It
SHALL NOT perform inference or provider-health checks in the browser, report
browser permissions as terminal permissions, or fall back to operator models
or bring-your-own-key routes.

#### Scenario: Developer has an approved terminal credential
- **WHEN** a developer selects Claude Code and a model that Claude Code can send unchanged
- **THEN** the page SHALL offer one shell-safe, temporary Bash or Zsh direct launch that does not require Agent Observability
- **AND** the launch SHALL use the complete saved-catalog URL without `/v1`, use the selected public ID or alias for both the main and background model, and reference a local Grafana bearer variable
- **AND** the launch SHALL NOT run without a nonempty value for that variable or persist the connection settings

#### Scenario: Developer needs access
- **WHEN** the preview is available but the developer needs a Grafana terminal grant
- **THEN** the page SHALL offer a copyable request for read, discovery and Messages access scoped to the named catalog and stack, without requesting catalog writes or provider keys
- **AND** it SHALL explain that the URL does not scope the bearer and that an admin must disclose any broader effective permissions
- **AND** the signed-in Messages action SHALL NOT gate copying the request once discovery succeeds

#### Scenario: Developer checks inference
- **WHEN** the developer wants to check the terminal connection
- **THEN** the instructions SHALL identify the expected destination and credential source and offer a small explicit prompt with a cost warning
- **AND** the instructions SHALL describe a successful normal reply as basic inference evidence for that session only
- **AND** they SHALL explain likely actions for 401, 403, 404 and 424, token expiry and revocation, and ending the temporary local setup

#### Scenario: Setup is unavailable or unverified
- **WHEN** discovery fails or returns no selectable model, the destination cannot safely carry a bearer, or the namespace uses Grafana Cloud's naming convention without a trusted readiness signal
- **THEN** the page SHALL NOT offer an actionable launch
- **AND** discovery SHALL NOT be treated as evidence that provider credentials work
- **AND** for a Cloud-style namespace with a valid selection and destination, the page SHALL still offer the admin request to confirm support for stored keys without identifying the deployment by namespace alone
- **AND** a source-backed recipe SHALL be labeled Preview until an approved run of an exact pinned stock Claude Code version demonstrates the named-catalog workflow

## ADDED Requirements

### Requirement: Optional Agent Observability handoff for Claude Code

After showing usable direct Claude Code instructions for a saved catalog, and when the signed-in account has the catalog Messages action, the app SHALL offer an optional Agent Observability setup preview. The handoff SHALL NOT change the inference URL, model selection, credential or permissions, or require Agent Observability to use the direct instructions.

#### Scenario: Open setup on this stack

- **WHEN** a developer chooses to open Agent Observability setup
- **THEN** the app SHALL link to the Agent Observability coding-agent setup page on the same Grafana origin and subpath, without passing catalog data, session data or credentials
- **AND** the app SHALL recommend metadata-only capture and explain what it sends before navigation

#### Scenario: Use an existing capture setup

- **WHEN** a developer opens the Already configured option
- **THEN** the app SHALL offer an explicitly optional launch command using the same catalog, model choices and local inference credential when the Claude capture plugin is already enabled in trusted user settings for the intended stack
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
