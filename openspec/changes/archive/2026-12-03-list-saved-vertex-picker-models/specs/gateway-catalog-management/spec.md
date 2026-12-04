## MODIFIED Requirements

### Requirement: Browse models when adding to a saved provider
A writer with read, update, and `modelcatalogs/available-models:get` access SHALL be able to search a saved provider's listing and type a custom ID in the same model ID field. Opening the list SHALL fetch once or reuse a pending request for the same saved provider. Focusing alone and filtering an open list SHALL NOT request a listing. Selecting a result SHALL fill the field without saving.

#### Scenario: Writer adds a listed model
- **WHEN** the writer opens the model ID field and searches the returned IDs
- **THEN** clicking a match or pressing Enter on a highlighted match SHALL fill the same field
- **AND** **Add model** SHALL keep the existing validation, defaults and save behavior

#### Scenario: Writer browses before adding the first model
- **WHEN** a writer with listing permission connects a provider and its credential is saved
- **THEN** the model ID field SHALL offer suggestions even if the provider has no configured models

#### Scenario: Create flow or listing permission absent
- **WHEN** a writer opens the create form or adds a model to a saved provider without listing permission
- **THEN** the page SHALL NOT offer browsing or call the listing action
- **AND** the writer adding a model SHALL be able to enter its ID manually

### Requirement: Provider serving settings on the catalog page
Each saved provider card SHALL show its saved serving mode and explain the qualified selector. It SHALL offer one model picker at a time: to add listed models in listed-only mode, or to edit **Blocked model IDs** in serve-every mode. In listed-only mode the card SHALL hide the add-blocked-ID control and offer removal of retained blocked IDs. Existing listed models SHALL remain visible and editable in either mode.

#### Scenario: Provider connected without listed models
- **WHEN** a writer opens a saved provider's card before listing a model
- **THEN** the settings SHALL be available and the page SHALL distinguish having no listed models from serving no models

#### Scenario: Writer disables unlisted serving
- **WHEN** a writer turns the switch off and the update succeeds
- **THEN** the provider SHALL serve only listed models, the blocked-ID picker SHALL be hidden, and the saved blocklist SHALL be retained

#### Scenario: Writer enables unlisted serving
- **WHEN** a writer turns on **Serve every model** and the update succeeds
- **THEN** the add-listed-model control SHALL be replaced by the blocklist editor without changing listed models

#### Scenario: Writer edits the blocklist while listed-only
- **WHEN** a writer opens a provider card in listed-only mode
- **THEN** the card SHALL offer to add listed models and, when there are retained blocked IDs, display them with a removal control and explain that they still restrict listed targets. It SHALL NOT offer to add blocked IDs

#### Scenario: Writer edits the blocklist in serve-every mode
- **WHEN** a writer opens a provider card in serve-every mode
- **THEN** the editor SHALL show the saved blocklist and accept a typed ID, with suggestions only when the writer may list provider models

#### Scenario: Read-only catalog
- **WHEN** a user can read but not update the catalog
- **THEN** the card SHALL show its serving mode and any saved blocked IDs read-only

### Requirement: Documented Claude suggestions for a saved Vertex account
The saved Vertex picker SHALL call the existing writer listing action only when explicitly opened. It SHALL show only the returned Claude IDs and state that project access is not checked. It SHALL allow manual entry on every outcome and SHALL NOT issue requests on typing, save, or page arrival.

#### Scenario: Picker has a documented ID at the saved location
- **WHEN** a permitted writer opens the Vertex picker
- **THEN** it SHALL show applicable IDs only from the saved account's live listing
- **AND** choosing a suggestion SHALL fill the field but neither save nor probe

#### Scenario: An ID or location has no evidence
- **WHEN** the listing returns no matching suggestion for the location or the desired ID is absent
- **THEN** the writer SHALL still be able to type and save any ID passing the existing validation
