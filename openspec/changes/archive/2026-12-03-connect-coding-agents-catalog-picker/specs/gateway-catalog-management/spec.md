## ADDED Requirements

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
