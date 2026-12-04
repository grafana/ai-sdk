## ADDED Requirements

### Requirement: Coding-agent connection guide
The AI Gateway app SHALL expose **Connect coding agents** in Grafana navigation
for users with catalog read access. The page SHALL show one agent guide at a
time. It SHALL use a saved catalog in the current namespace and that catalog's
signed-in `GET /config` as its only model source.

#### Scenario: Reader selects a catalog without discovery permission
- **WHEN** the user can list model catalogs but cannot discover a selected catalog's models
- **THEN** the page SHALL tell the user what permission to request for the catalog without fetching its config or displaying setup settings

#### Scenario: Catalog or model choice is unambiguous
- **WHEN** exactly one catalog is listed or exactly one canonical model is returned for the selected catalog
- **THEN** the page SHALL preselect that catalog or canonical model respectively
- **AND** explicit aliases SHALL remain selectable but SHALL NOT count as additional canonical models

#### Scenario: User switches the active guide
- **WHEN** the user switches agents without changing the catalog or model
- **THEN** the page SHALL keep those choices and show only the selected agent's guide
- **AND** an agent without a verified setup path SHALL explain why instead of showing connection commands

#### Scenario: Catalog and model are resolved
- **WHEN** Grafana authorizes discovery and the page has a selected public model ID or explicit alias
- **THEN** the guide SHALL receive the exact selector and the catalog URL, with Grafana's app subpath and the current namespace and catalog name
- **AND** the page SHALL NOT present discovery or a signed-in user's action hints as proof of terminal access
- **AND** opening the guide or making selections SHALL NOT invoke a model, check provider health, issue credentials, verify terminal access, or use the operator catalog or BYOK
- **AND** the browser SHALL NOT request writer-only inventory; cold `/config` discovery for a catalog that opts into unlisted models MAY use the existing bounded provider inventory lookup

#### Scenario: Catalog changes or cannot be used
- **WHEN** a selected catalog changes, disappears, fails discovery or has no models
- **THEN** the page SHALL ignore superseded responses and stop showing any setup for the unusable selection
- **AND** refreshing SHALL keep a still-valid catalog and model but SHALL NOT silently replace a deleted catalog with another catalog
- **AND** it SHALL distinguish empty, denied, missing and unavailable states, and offer another catalog or permission-appropriate guidance where applicable

#### Scenario: User considers session capture
- **WHEN** the user reads about session insights after selecting a catalog and model for a guide
- **THEN** the page SHALL explain that Gateway-only use requires no local tooling and optional Agent Observability can capture local tool activity using the same catalog, model and Grafana permissions
- **AND** the page SHALL NOT enable or configure capture or show this comparison for an unusable selection
