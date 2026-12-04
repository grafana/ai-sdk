## ADDED Requirements

### Requirement: Preview a Claude Code connection to a saved catalog
The coding-agent page SHALL offer a Claude Code setup preview for a selected
saved catalog and public model after Grafana authorizes discovery. The
preview SHALL NOT issue, read, prompt for, store, or copy a credential. It
SHALL NOT perform inference or provider-health checks in the browser, report
browser permissions as terminal permissions, or fall back to operator models
or bring-your-own-key routes.

#### Scenario: Developer has an approved terminal credential
- **WHEN** a developer selects Claude Code and a model that Claude Code can send unchanged
- **THEN** the page SHALL offer one shell-safe, temporary Bash or Zsh launch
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
