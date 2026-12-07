## ADDED Requirements

### Requirement: Preview a Claude Code connection to a saved catalog
The coding-agent page SHALL offer a Claude Code setup preview for a selected
saved catalog, with an optional override from authorized model discovery. The
preview SHALL NOT issue, read, prompt for, store, or copy a credential. It
SHALL NOT perform inference or provider-health checks in the browser, report
browser permissions as terminal permissions, or fall back to operator models
or bring-your-own-key routes.

#### Scenario: Developer has an approved terminal credential
- **WHEN** a developer selects Claude Code and a saved catalog with no override or an override Claude Code can send unchanged
- **THEN** the Launch step SHALL offer one shell-safe, temporary Bash or Zsh command, with an on-demand view of the exact copied text
- **AND** the launch SHALL use the complete saved-catalog URL without `/v1` and reference a local Grafana bearer variable
- **AND** it SHALL leave the agent's model settings unchanged without an override, or set the main model and Haiku default to the explicit public ID or alias
- **AND** the launch SHALL NOT run without a nonempty value for that variable or persist the connection settings

#### Scenario: Developer needs access
- **WHEN** the preview is available but the developer needs a Grafana terminal grant
- **THEN** a disclosure on the Launch step SHALL offer a copyable request for read and Messages access for the terminal identity on that catalog and stack, with separate signed-in discovery for an optional override, and no writes or provider keys
- **AND** it SHALL explain that the URL does not scope the bearer and that an admin must disclose any broader effective permissions
- **AND** the browser's signed-in Messages action SHALL NOT gate copying the request

#### Scenario: Developer checks inference
- **WHEN** the developer proceeds to Check connection from an available launch
- **THEN** the step SHALL offer a small explicit prompt with a cost warning and describe a normal reply as basic inference evidence for that session only
- **AND** a disclosure SHALL identify the expected destination and credential source, compare the model only when an override was selected, and explain likely actions for 401, 403, 404 and 424, token expiry and revocation, and undoing the temporary local setup
- **AND** a 404 with a correct catalog URL or an unknown-model error SHALL point the developer back to the optional override and a new launch, without promising automatic model discovery or a compatible default
- **AND** neither advancing to this step nor copying text SHALL be displayed as verification

#### Scenario: Setup is unavailable or unverified
- **WHEN** the destination cannot safely carry a bearer or the namespace uses Grafana Cloud's naming convention without a trusted readiness signal
- **THEN** the page SHALL NOT offer an actionable launch or advance to Check connection
- **AND** optional discovery SHALL NOT be treated as evidence that provider credentials work or a prerequisite for a catalog-only launch
- **AND** for a Cloud-style namespace with a valid selection and destination, the page SHALL still offer the admin request to confirm support for stored keys without identifying the deployment by namespace alone
- **AND** a source-backed recipe SHALL be labeled Preview until an approved run of an exact pinned stock Claude Code version demonstrates the named-catalog workflow
