## ADDED Requirements

### Requirement: Snapshot served models for OpenCode and Pi

The page SHALL list every model the selected catalog serves for OpenCode and Pi, including fixed and discovered models. It SHALL use the signed-in user's session to request the catalog's Anthropic `GET /v1/models` listing, follow all pages, and keep the ordering stable. The listing SHALL NOT use the setup token or run inference.

#### Scenario: Listing pending

- **WHEN** the page has not finished loading the selected catalog's listing for OpenCode or Pi
- **THEN** it SHALL show a loading placeholder and SHALL NOT offer the JSON configuration

#### Scenario: Listing fails

- **WHEN** a page of the selected catalog's listing fails
- **THEN** the page SHALL show a short error and offer retry from the first page, without offering partial or stale JSON configuration

## MODIFIED Requirements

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
