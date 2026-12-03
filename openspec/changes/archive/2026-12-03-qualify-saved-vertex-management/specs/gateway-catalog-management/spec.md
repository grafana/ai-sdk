## ADDED Requirements

### Requirement: Select an explicit publisher on Vertex model targets
The app SHALL show Google Vertex AI as a connection, with Claude via Anthropic as the only implemented publisher. A newly selected Vertex primary or fallback MAY preselect Anthropic, but access and publisher selection SHALL be independent of the connection. Writers SHALL send the exact selected publisher and the bare Claude model ID on each Vertex target.

#### Scenario: Add or change a Vertex model
- **WHEN** a writer adds a model or selects a Vertex primary or fallback
- **THEN** the app SHALL display Anthropic as the supported publisher and SHALL save `publisher: anthropic` and the bare `model` on that target
- **AND** it SHALL NOT add publisher to the connection or any non-Vertex target

#### Scenario: Add a blocked Vertex model
- **WHEN** a writer enters a bare Anthropic model ID in the Vertex blocklist picker
- **THEN** the update SHALL store `anthropic/<model>` for that instance without changing credentials or probing Google

## MODIFIED Requirements

### Requirement: New providers connected in the app serve unlisted models
The shared provider form SHALL disclose that a new provider serves its supported unlisted models and save that provider with `serveAllModels: true`. This applies on catalog creation and when connecting another provider. The form SHALL NOT change other providers or the API default for an omitted field.

#### Scenario: Create with one provider and no listed models
- **WHEN** a writer creates a catalog in the app
- **THEN** the app SHALL save its first provider enabled for unlisted serving, with no listed models required

#### Scenario: Connect a provider on a saved catalog
- **WHEN** a writer connects another provider in the app
- **THEN** the update SHALL enable unlisted serving for that provider alone and preserve existing providers and listed models
