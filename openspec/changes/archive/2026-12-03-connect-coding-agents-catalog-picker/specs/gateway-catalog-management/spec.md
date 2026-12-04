## ADDED Requirements

### Requirement: Read-only coding-agent catalog selection
The AI Gateway app SHALL expose **Connect coding agents** in Grafana navigation
for users with catalog read access. Users SHALL be able to choose multiple
agents and one saved catalog from the current namespace. The page SHALL use the
signed-in user's `GET /config` on that catalog as its only model source.

#### Scenario: Reader opens the page
- **WHEN** the user can list model catalogs but cannot discover catalog models
- **THEN** the user SHALL see the catalog choices and a separate discovery permission message, and the page SHALL NOT fetch catalog config

#### Scenario: Invoker inspects catalog choices
- **WHEN** Grafana authorizes discovery and returns public model IDs and aliases
- **THEN** the page SHALL offer those IDs and distinguish each alias from its canonical ID
- **AND** the catalog URL SHALL preserve Grafana's app subpath and use the current namespace and selected catalog name
- **AND** the page SHALL NOT present discovery or the browser's Messages or Chat Completions actions as proof of provider health or terminal access
- **AND** the page SHALL NOT make inference, provider-health, provider inventory or credential-issuance requests, use the operator catalog or BYOK, or supply a CLI recipe

#### Scenario: Catalog changes or becomes unavailable
- **WHEN** the user selects a different catalog or refreshes the catalog list
- **THEN** the page SHALL clear the previous model choice and ignore superseded responses
- **AND** the page SHALL distinguish empty results from denied, missing or unavailable resources and unusable stored configuration, without diagnosing provider keys

#### Scenario: Agent setup is not verified
- **WHEN** the user inspects the agent choices
- **THEN** selected Claude Code, OpenCode and Pi profiles SHALL say that setup is unavailable pending saved-catalog verification, and SHALL surface missing protocol-action hints separately
- **AND** Codex SHALL be disabled with an explanation that it needs a saved-catalog Responses endpoint

#### Scenario: Reader compares connection options
- **WHEN** the user reads below the shared catalog and model picker
- **THEN** the page SHALL describe Gateway-only use without local tooling and explain that optional Agent Observability tooling can capture local tool activity for richer session insights
- **AND** the page SHALL explain that both use the same catalog, model settings and Grafana permissions, without enabling or configuring either option
- **AND** the comparison SHALL be separately named and noninteractive, with no selection or activation controls
