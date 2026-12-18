## MODIFIED Requirements

### Requirement: Catalog agent setup

The Gateway app SHALL expose a Connect coding agent page marked Preview until the stock clients have been verified in the supported environments. It SHALL offer Claude Code and OpenCode and mark the other planned agents as unavailable. An agent choice SHALL change only the instructions, not key scope. The page SHALL NOT run inference or claim it verified a connection.

#### Scenario: User selects a catalog

- **WHEN** a catalog invoker with catalog read access opens the page
- **THEN** the page SHALL offer the stack's catalogs and use the selected catalog for the configuration

#### Scenario: User cannot invoke catalogs

- **WHEN** the signed-in user lacks catalog invoke access or the key API refuses them with 403
- **THEN** the page SHALL explain that the user can ask an administrator for the Editor basic role or, where assignable, the Model invoker role, and SHALL NOT allow setup to continue

## ADDED Requirements

### Requirement: Copy OpenCode configuration

The page SHALL offer OpenCode JSON in the native provider format for Chat Completions at the selected catalog URL plus `/v1`. The JSON SHALL reference the Gateway token through an environment variable, never include its value, and list the selected catalog's configured model IDs and display names as literal data, not config substitutions. The page SHALL offer a separate copyable token export.

#### Scenario: Start with a configured catalog model

- **WHEN** a token and a selected catalog with configured models are available
- **THEN** the page SHALL explain where to put the JSON and how to select a model with `/models` in OpenCode

#### Scenario: The catalog lists no configured models

- **WHEN** the selected catalog has no configured model entries
- **THEN** the page SHALL explain that there is no configured model to copy and link to manual model instructions rather than emitting a placeholder configuration
