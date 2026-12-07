# gateway-catalog-management Specification

## Purpose
Lets stack administrators manage the stack's `ModelCatalog` resources from the Gateway app, with write-only provider keys, and shows callers each catalog's base URL.

## Requirements

### Requirement: Catalog page
The app SHALL have a model catalogs page that lists the request namespace's `ModelCatalog` resources with their names, base URLs, provider types and provider and model counts, and a page per catalog that shows its base URL and each provider with its type and the models whose primary it is, with their display names, aliases and fallbacks. It SHALL read and write catalogs only through the `ModelCatalog` API as the signed-in user.

#### Scenario: Reader opens the page
- **WHEN** a user who may read catalogs opens the catalog page
- **THEN** the page SHALL list every catalog in the namespace with its base URL, its provider types and its provider and model counts

#### Scenario: Reader opens a catalog
- **WHEN** a user who may read catalogs opens a catalog's page
- **THEN** the page SHALL show each provider and the models it serves, and SHALL show a model's details read-only

#### Scenario: No catalogs
- **WHEN** the namespace holds no catalog
- **THEN** the page SHALL say so, and SHALL offer to create one only to a user who may create catalogs

### Requirement: Catalog writes from the page
A user who may create catalogs SHALL be able to create one with a name and one provider, its key and an operator-allowed endpoint where applicable, then open the saved catalog's page on success. On a stored catalog, a writer SHALL be able to connect and remove providers, replace keys, add, edit and remove models, and delete the catalog from its page after confirming. Each change to the stored catalog SHALL be saved when the writer confirms it, as one update that keeps the loaded object's metadata, including its resource version, and the page SHALL continue from the object the update returns. Removing a provider SHALL remove its key and the models whose primary it is after confirmation, but SHALL be disabled if this would remove the last provider or a surviving model falls back to it.

#### Scenario: Admin creates a catalog
- **WHEN** an Admin enters a valid name and provider details and creates a catalog
- **THEN** the page SHALL send one create with the provider and its secure key and an empty model map, then open the saved catalog's page

#### Scenario: Admin connects the first provider
- **WHEN** an Admin starts a new catalog, or connects another provider from its saved page
- **THEN** the app SHALL use the same provider fields for both flows, with a required endpoint for OpenAI-compatible, an optional endpoint for native providers, and no model input on create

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

### Requirement: Catalog defaults
The page SHALL ask only for what a common catalog needs, and derive the rest. A new provider SHALL be named after its type, and the page SHALL ask for a name only when the catalog already has a provider with that name. A model added by its provider model ID SHALL use that ID as its model ID and display name. A model's ID, display name, description, aliases, primary and fallbacks SHALL be editable from the model, with the display name defaulting to the ID when left empty. Provider and catalog names SHALL be fixed once saved.

#### Scenario: Writer adds a provider model
- **WHEN** a writer adds the provider model `claude-sonnet-4-6` to the `anthropic` provider
- **THEN** the catalog SHALL gain the model `claude-sonnet-4-6`, named `claude-sonnet-4-6`, with primary `anthropic` and `claude-sonnet-4-6`

#### Scenario: Second account of a type
- **WHEN** a writer connects a provider of a type whose name the catalog already uses
- **THEN** the page SHALL ask for the new provider's name, suggesting the type with the first free number

#### Scenario: Writer changes a model's ID
- **WHEN** a writer gives a stored model another ID and saves
- **THEN** the update SHALL carry the model under the new ID only, with its other fields unchanged

### Requirement: Controls follow the caller's permissions
The page SHALL decide each control from the signed-in user's Grafana permissions for the `ModelCatalog` actions `get`, `create`, `update` and `delete`, never from the org role. Without `get` it SHALL show no catalog content; without `create`, `update` or `delete` the matching control SHALL be absent.

#### Scenario: Viewer
- **WHEN** a Viewer opens the catalog page and a catalog
- **THEN** they SHALL see the catalog read-only, with no control to create, change or delete

#### Scenario: Editor without the writer role
- **WHEN** an Editor who doesn't hold `aigateway:catalogwriter` opens the catalog page and a catalog
- **THEN** they SHALL see the catalog read-only, with no control to create, change or delete

#### Scenario: Permissions independent of org role
- **WHEN** a user's permissions grant or lack a catalog write action independently of their org role
- **THEN** the matching control SHALL follow the permission

### Requirement: Write-only provider keys
A key entered on the page SHALL be sent only as `secure.<provider>.create` for that provider. The page SHALL never display a stored key or request one. The page SHALL NOT show a saved-key badge. A writer SHALL have a control to replace a provider's key. The replacement dialog SHALL identify the saved custom endpoint or the native destination.

#### Scenario: Key after saving
- **WHEN** a provider is saved with a key, the catalog is reopened, or the list is shown
- **THEN** the page SHALL NOT contain the key or a saved-key badge
- **AND** no response the page fetches and no browser console message SHALL contain the key

#### Scenario: Key on create
- **WHEN** a writer creates a catalog with its first provider
- **THEN** the create SHALL carry the key only as `secure.<provider>.create`

#### Scenario: Key on connect
- **WHEN** a writer connects a provider with a key
- **THEN** the update SHALL carry the key as `secure.<provider>.create`

### Requirement: Unchanged keys are omitted
An update SHALL omit the secure value of every provider whose stored key the writer did not replace, so the platform keeps it. It SHALL send `create` for a replaced key or a new provider's key, and `remove` for the key of a removed provider. A provider's type SHALL NOT change once connected, because its key belongs to that type's account.

#### Scenario: Edit without touching a key
- **WHEN** a writer changes a model
- **THEN** the update SHALL carry no secure value, and the stored keys SHALL be kept

#### Scenario: Replacing a key
- **WHEN** a writer replaces a provider's key and saves
- **THEN** the update SHALL carry only that provider's `create`

#### Scenario: Removing a provider
- **WHEN** a writer removes a provider and confirms
- **THEN** the update SHALL carry `remove` for its stored key

### Requirement: Platform errors as returned
When the platform refuses a read or write, the page SHALL show the message the platform returned, in the dialog of the refused change when there is one, and SHALL keep the change's input. The page SHALL refuse locally a missing value, a provider name or model ID the catalog already has, and a name, ID or alias outside the platform's format: Grafana's resource name rules for the catalog name, DNS labels for provider names, and the Gateway's public ID format for model IDs and aliases. It SHALL check the catalog name as the writer types, and SHALL show the catalog's URL only for a valid name. Other fields SHALL show a format error once the writer leaves them, and a missing value only when the writer saves; a shown error SHALL clear as soon as its value becomes valid. Collisions between aliases and IDs, and policy rules, SHALL be left to admission.

#### Scenario: Admission refuses a catalog
- **WHEN** admission refuses a create or update
- **THEN** the page SHALL show the returned message, and SHALL NOT show any entered key

#### Scenario: Taken model ID
- **WHEN** a writer adds a provider model whose ID the catalog already has
- **THEN** the page SHALL refuse to send the request and say which ID is taken

#### Scenario: Writer fixes a value
- **WHEN** a field shows an error and the writer corrects its value
- **THEN** the error SHALL disappear without another save

#### Scenario: Invalid catalog name
- **WHEN** a writer types a catalog name with a character Grafana refuses
- **THEN** the page SHALL say which characters are allowed, and SHALL NOT show a URL for it

### Requirement: Catalog base URLs on the overview
For a user who may read catalogs, the overview page SHALL list each catalog in the namespace with its base URL, the Gateway URL followed by `/modelcatalogs/{name}`, with a copy control and a link to the catalog's page. For other users it SHALL NOT request catalogs.

#### Scenario: Catalogs exist
- **WHEN** a reader opens the overview and the namespace holds catalogs
- **THEN** the overview SHALL show each catalog's base URL

#### Scenario: Catalogs can't be loaded
- **WHEN** listing catalogs fails
- **THEN** the overview SHALL show the returned message in the catalog section, and the rest of the page SHALL still render

### Requirement: Catalog management evidence
Jest tests SHALL cover the request bodies, the defaults, the permission matrix, write-only keys, local checks, error display and the overview. Playwright tests against Grafana with the built plugin SHALL cover an Admin creating a catalog, editing and adding models, replacing a key, connecting and removing a provider, and deleting a catalog with keys never displayed, Viewer and Editor read-only pages, and the overview's base URLs.

#### Scenario: End-to-end suite
- **WHEN** the plugin end-to-end suite runs
- **THEN** it SHALL exercise the catalog page in a browser as Admin, Editor and Viewer

### Requirement: Check the saved catalog from its page
The saved catalog page SHALL offer an explicit **Check health** action only when the catalog has a connected provider and the caller may read the catalog and has the `modelcatalogs/health` `get` permission. After a successful create, the saved page SHALL check once if the caller has both permissions. It SHALL NOT check on refresh, ordinary arrival, other saves, or from the list or overview. It SHALL prevent duplicate submissions while checking and report route failures separately from probe results.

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
- **WHEN** a writer with health permission arrives from a successful catalog create
- **THEN** the page SHALL run one check using the saved catalog and show the usual result
- **AND** refreshing or returning to that page SHALL NOT start another check

### Requirement: Show results until the catalog is edited or left
The saved catalog page SHALL show only non-`ok` outcomes as fixed warning or error badges on provider cards, model rows and fallbacks in model details. It SHALL summarize results beside **Providers** in a polite live region without adding content beside the page actions. It SHALL explain that the check uses model listings, not inference. It SHALL clear results on a new check, successful save, or navigation and disregard stale results.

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
- **WHEN** a check reports any outcome other than `ok`
- **THEN** the page SHALL show a warning badge beside **Providers** counting one problem per non-`ok` provider, primary target, or fallback target

### Requirement: Browse models when adding to a saved provider
A writer with read, update, and `modelcatalogs/available-models:get` access SHALL be able to search a saved provider's listing and type a custom ID in the same model ID field. Opening the list SHALL fetch once or reuse a pending request for the same saved provider. Focusing alone and filtering an open list SHALL NOT request a listing. Selecting a result SHALL fill the field without saving.

#### Scenario: Writer adds a listed model
- **WHEN** the writer opens the model ID field and searches the returned IDs
- **THEN** clicking a match or pressing Enter on a highlighted match SHALL fill the same field
- **AND** **Add model** SHALL keep the existing validation, defaults and save behavior

#### Scenario: Writer browses before adding the first model
- **WHEN** a writer with listing permission connects a provider and its key is saved
- **THEN** the model ID field SHALL offer suggestions even if the provider has no configured models

#### Scenario: Create flow or listing permission absent
- **WHEN** a writer opens the create form or adds a model to a saved provider without listing permission
- **THEN** the page SHALL NOT offer browsing or call the listing action
- **AND** the writer adding a model SHALL be able to enter its ID manually

### Requirement: The listing does not gate manual model entry
The **Add model** form SHALL accept IDs that are absent from the list, subject to the same validation as manual entry before listing was available. It SHALL show progress, incomplete results, an empty listing, and failure as distinct states without overwriting or disabling manual entry.

#### Scenario: Writer leaves search without confirming
- **WHEN** the writer presses Tab or Escape with a suggestion highlighted
- **THEN** the list SHALL close without replacing the typed model ID

#### Scenario: Listing is empty or fails
- **WHEN** the provider has no suggestions or a listing cannot be obtained
- **THEN** the picker SHALL show a fixed explanation, and the writer SHALL be able to add a custom ID

#### Scenario: Writer reopens the picker while the listing is pending
- **WHEN** the writer closes and reopens the picker before its request settles
- **THEN** the picker SHALL reuse that request and display its result; a successful catalog save SHALL invalidate pending requests for reuse

#### Scenario: Listing or health check is busy
- **WHEN** either action receives `429`
- **THEN** the page SHALL explain that another check is running and suggest trying again shortly

#### Scenario: Catalog changes while listing
- **WHEN** the catalog is saved or the writer closes the picker or leaves the catalog while a listing is in flight
- **THEN** the closed picker or superseded view SHALL NOT display the late result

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
- **THEN** the editor SHALL show the saved blocklist and accept a typed ID, with suggestions from the saved account on demand only when the writer may list provider models

#### Scenario: Read-only catalog
- **WHEN** a user can read but not update the catalog
- **THEN** the card SHALL show its serving mode and any saved blocked IDs read-only

### Requirement: Save each serving action without key changes
Toggling **Serve every model**, adding an ID, or removing an ID SHALL each send one versioned update without secure values or changes to listed models. Typing or choosing a suggestion SHALL NOT save. A write SHALL NOT start a provider listing or health check. The card SHALL display the saved settings until the write succeeds.

#### Scenario: Enable serving with an empty or prepared blocklist
- **WHEN** the writer turns the switch on with an empty or previously saved blocklist
- **THEN** the page SHALL send one update enabling unlisted serving with that same blocklist, without requiring another action

#### Scenario: Refused update
- **WHEN** admission rejects a blocklist conflict or the platform detects a stale resource version
- **THEN** the card SHALL show the returned error, retain any ID being added for correction, and leave the saved policy unchanged by this attempted edit

### Requirement: New providers connected in the app serve unlisted models
The shared provider form SHALL disclose that a new provider serves every model and save that provider with `serveAllModels: true`. This applies on catalog creation and when connecting another provider. The form SHALL NOT change other providers or the API default for an omitted field.

#### Scenario: Create with one provider and no listed models
- **WHEN** a writer creates a catalog in the app
- **THEN** the app SHALL save its first provider enabled for unlisted serving, with no listed models required

#### Scenario: Connect a provider on a saved catalog
- **WHEN** a writer connects another provider in the app
- **THEN** the update SHALL enable unlisted serving for that provider alone and preserve existing providers and listed models

### Requirement: Preserve API-managed candidate policies
The catalog page SHALL leave editing `skills` and `serverFallbacks` to the API. It SHALL preserve those fields on retained targets through page saves and SHALL NOT retarget a policy-bearing entry to a different provider or backend model. Writers MAY still remove a target where the page permits it.

#### Scenario: Save a model with stored policies
- **WHEN** a writer edits a model's display fields or public ID, or changes the order of its fallbacks
- **THEN** the saved spec SHALL carry the existing policies unchanged on each retained target

#### Scenario: Retargeting would move a grant
- **WHEN** a target has an API-set policy
- **THEN** the page SHALL leave changes to that entry's provider and backend model to the API rather than silently dropping or transferring the policy

### Requirement: Coding-agent connection guide
The AI Gateway app SHALL expose **Connect coding agents** in Grafana navigation
for users with catalog read access. The page SHALL show one active step at a
time: **Choose agent and catalog**, **Launch**, or **Check connection**. It
SHALL use a saved catalog in the current namespace and that catalog's
signed-in `GET /config` as its only source for optional model overrides.

#### Scenario: User selects a catalog without an override
- **WHEN** the user selects a saved catalog or exactly one catalog is listed and no previous choice was removed
- **THEN** the page SHALL let an eligible agent continue without reading catalog config or choosing a model
- **AND** the guide SHALL leave model choice to the client and SHALL NOT promise that the catalog serves its choice

#### Scenario: User opens model overrides
- **WHEN** the user opens the override choice for the selected catalog
- **THEN** the page SHALL list its exact public model IDs and aliases using signed-in discovery, or explain the missing discovery permission
- **AND** it SHALL NOT select an override implicitly, even for a single returned model, and SHALL let the user return to agent defaults
- **AND** discovery denial or an empty model list alone SHALL NOT block catalog-only setup

#### Scenario: User switches the active guide
- **WHEN** the user switches agents without changing the catalog or model
- **THEN** the page SHALL keep those choices
- **AND** the Choose step SHALL explain why an unsupported agent cannot continue instead of showing connection commands

#### Scenario: User moves between setup steps
- **WHEN** an eligible guide has a selected catalog, with or without a valid model override
- **THEN** the user SHALL be able to continue to its Launch step and then to Check connection if the guide can supply verification instructions
- **AND** the page SHALL label the current step, move focus to its heading on navigation, and keep valid choices when going back or changing the selection
- **AND** navigating to Check connection SHALL NOT represent a verified terminal connection

#### Scenario: Setup context reaches the guide
- **WHEN** the user continues to Launch
- **THEN** the guide SHALL receive the catalog URL, including Grafana's app subpath, namespace and catalog name, and the exact model override if one was chosen
- **AND** the page SHALL NOT present discovery or a signed-in user's action hints as proof of terminal access
- **AND** opening the guide or making selections SHALL NOT invoke a model, check provider health, issue credentials, verify terminal access, or use the operator catalog or BYOK
- **AND** the browser SHALL NOT request writer-only inventory; cold `/config` discovery for a catalog that opts into unlisted models MAY use the existing bounded provider inventory lookup

#### Scenario: Catalog changes or cannot be used
- **WHEN** a selected catalog changes, disappears, or is known to have an unusable configuration
- **THEN** the page SHALL ignore superseded responses, clear an override when changing catalogs, and stop offering setup for the unusable selection
- **AND** refreshing SHALL keep a still-valid catalog and override but SHALL NOT silently replace a deleted catalog with another catalog
- **AND** it SHALL distinguish empty, denied, missing and unavailable states, and offer another catalog or permission-appropriate guidance where applicable

#### Scenario: Guide offers optional session capture
- **WHEN** a guide provides optional Agent Observability guidance
- **THEN** the guide SHALL place it after manual verification instructions, without requiring it to use the Gateway or changing catalog access
- **AND** moving between setup steps SHALL NOT enable or configure capture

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
