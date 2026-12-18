## ADDED Requirements

### Requirement: Manage a saved Vertex account
The shared create and connect form SHALL support Vertex with public project and location and a write-only service-account credential. A catalog writer SHALL be able to edit the public fields or rotate the whole credential using the saved resource version without changing provider name or type. The app SHALL neither fetch nor persist stored credential material in the browser.

#### Scenario: Writer connects a Vertex account
- **WHEN** a writer connects Vertex at catalog creation or on a saved catalog
- **THEN** the write SHALL include public destination and serving configuration in the spec and one JSON string with `clientEmail` and `privateKey` in `secure.<instance>.create`, preserving key line breaks
- **AND** the form SHALL NOT offer an endpoint, credential source or quota override
- **AND** it SHALL NOT start any health or listing request on save or page arrival
- **AND** changing type before submitting SHALL discard the previous credential draft

#### Scenario: Writer edits or rotates a Vertex account
- **WHEN** a writer edits the destination or replaces the credential
- **THEN** the destination edit SHALL omit secure values, and credential replacement SHALL write only the new secure entry for the named instance
- **AND** neither SHALL change other providers or show the stored credential on read

### Requirement: Documented Claude suggestions for a saved Vertex account
The saved Vertex model field SHALL allow manual entry of exact model IDs, even without suggestions, subject to ordinary validation. When the writer may browse, its add-model or add-blocked-ID picker SHALL offer only evidence-backed examples for the saved location and label them as documented IDs whose project access is not checked. It SHALL NOT call a listing or health action to show them. This does not change which IDs can be saved or invoked.

#### Scenario: Picker has a documented ID at the saved location
- **WHEN** a permitted writer opens the Vertex picker
- **THEN** it SHALL show applicable documented examples independently of a provider listing
- **AND** choosing a suggestion SHALL fill the field but neither save nor probe

#### Scenario: An ID or location has no evidence
- **WHEN** the app has no documented suggestion for the location or the desired ID is absent
- **THEN** the writer SHALL still be able to type and save any ID passing the existing validation

## MODIFIED Requirements

### Requirement: Catalog writes from the page
A user who may create catalogs SHALL be able to create one with a name and one provider, its key and an operator-allowed endpoint where applicable, then open the saved catalog's page on success. On a stored catalog, a writer SHALL be able to connect and remove providers, replace keys, add, edit and remove models, and delete the catalog from its page after confirming. Each change to the stored catalog SHALL be saved when the writer confirms it, as one update that keeps the loaded object's metadata, including its resource version, and the page SHALL continue from the object the update returns. Removing a provider SHALL remove its key and the models whose primary it is after confirmation, but SHALL be disabled if this would remove the last provider or a surviving model falls back to it.

#### Scenario: Admin creates a catalog
- **WHEN** an Admin enters a valid name and provider details and creates a catalog
- **THEN** the page SHALL send one create with the provider and its secure key and an empty model map, then open the saved catalog's page

#### Scenario: Admin connects the first provider
- **WHEN** an Admin starts a new catalog, or connects another provider from its saved page
- **THEN** the app SHALL use the same provider fields for both flows, with a required endpoint for OpenAI-compatible, an optional endpoint for native Anthropic and OpenAI providers, the Vertex fields when selected, and no model input on create

#### Scenario: Admin changes a catalog
- **WHEN** an Admin connects or removes a provider, replaces a key, or adds, edits or removes a model, and confirms
- **THEN** the page SHALL send one update with the stored resource version, and SHALL show the result without reloading

#### Scenario: Admin removes the last model
- **WHEN** an Admin confirms removing the last model
- **THEN** the catalog SHALL have no models and keep its providers and keys

#### Scenario: Provider's primary models have fallbacks elsewhere
- **WHEN** a provider's primary models fall back to other providers and no surviving model falls back to the provider being removed
- **THEN** the page SHALL offer to remove the provider, its key and its primary models together, even if they are the last models
- **AND** it SHALL identify the models to be removed before confirmation, without promoting fallbacks or rewriting surviving models

#### Scenario: Admin removes the last provider
- **WHEN** an Admin views a catalog with only one provider
- **THEN** the provider's remove action SHALL be disabled and SHALL suggest deleting the catalog instead

#### Scenario: Provider used as a fallback
- **WHEN** another provider's model falls back to a provider
- **THEN** the page SHALL NOT offer to remove that provider, and SHALL say why

#### Scenario: Admin deletes a catalog
- **WHEN** an Admin deletes a catalog from its page and confirms
- **THEN** the catalog SHALL be deleted, and the page SHALL return to the list, which no longer shows it

#### Scenario: Concurrent edit
- **WHEN** a change is saved after another writer changed the same catalog
- **THEN** the page SHALL show the platform's conflict error and SHALL NOT overwrite the other change

### Requirement: Check the saved catalog from its page
The saved page SHALL offer **Check health** only with a connected provider, parent read access and `get` on `modelcatalogs/health`. Vertex SHALL only be checked on an explicit click. The page SHALL prevent duplicate submissions and separate route failures from probe results. Except for one check after creating a non-Vertex catalog with both permissions, it SHALL NOT check automatically on refresh, arrival, or save, or from the list or overview.

#### Scenario: Writer checks a catalog
- **WHEN** a caller with both permissions clicks **Check health** on a saved catalog with at least one provider
- **THEN** the page SHALL request one health check for that catalog and display its progress without modifying the catalog

#### Scenario: Caller may read or invoke but may not run health
- **WHEN** a caller without health permission opens a stored catalog
- **THEN** the page SHALL neither show the control nor request health results

#### Scenario: A saved catalog has no providers
- **WHEN** a writer tries to create a catalog without a provider
- **THEN** the catalog SHALL NOT be saved and the page SHALL NOT check health

#### Scenario: A writer arrives after creating a catalog
- **WHEN** a writer with health permission arrives from a successful non-Vertex catalog create
- **THEN** the page SHALL run one check using the saved catalog and show the usual result
- **AND** refreshing or returning to that page SHALL NOT start another check

#### Scenario: Writer arrives after creating a Vertex catalog
- **WHEN** a writer with health permission opens the page as a result of a successful Vertex catalog create
- **THEN** the page SHALL NOT request health on arrival

### Requirement: Show results until the catalog is edited or left
The saved page SHALL explain that health checks listings, not inference. It SHALL show fixed badges on provider cards, model rows and fallbacks, and summarize results beside **Providers** in a polite live region without adding content beside the actions. It SHALL clear results on a new check, successful save or navigation and disregard stale results.

#### Scenario: Catalog is saved while the check is running
- **WHEN** a check returns after the page saved an edit
- **THEN** the page SHALL NOT put those statuses on the edited provider or model rows

#### Scenario: Listing accepts one key but another fails
- **WHEN** a response lists the primary target but rejects a saved fallback provider's key
- **THEN** the page SHALL show the key rejection on the fallback provider and **Not checked** on the fallback target, with no badge on the primary

#### Scenario: All outcomes are OK
- **WHEN** the listing check reports `ok` for every provider, primary and fallback target
- **THEN** the page SHALL show one neutral **No problems found** badge beside **Providers** and no per-row success badge or tick

#### Scenario: Some outcomes need attention
- **WHEN** a check reports an outcome other than `ok` or an unchecked Vertex outcome
- **THEN** the page SHALL count one problem per non-`ok` provider, primary, or fallback except unchecked Vertex outcomes, and SHALL NOT show an all-clear when Vertex outcomes are unchecked

#### Scenario: Publisher listing succeeds but Vertex targets are not checked
- **WHEN** the Vertex provider reports `ok` and its targets report `notChecked`
- **THEN** the page SHALL label the provider outcome as a publisher listing read, and show that access to each target was not checked without treating it as unhealthy

### Requirement: Browse models when adding to a saved provider
A writer with read, update, and `modelcatalogs/available-models:get` access SHALL be able to search a saved provider's listing and type a custom ID in the same model ID field. For a non-Vertex provider, opening the list SHALL fetch once or reuse a pending request for the same saved provider. Vertex SHALL use the documented suggestions instead. Focusing alone and filtering an open list SHALL NOT request a listing. Selecting a result SHALL fill the field without saving.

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
- **THEN** the editor SHALL show the saved blocklist and accept a typed ID, with suggestions only when the writer may list provider models; for Vertex, use the documented examples and no listing action

#### Scenario: Read-only catalog
- **WHEN** a user can read but not update the catalog
- **THEN** the card SHALL show its serving mode and any saved blocked IDs read-only
