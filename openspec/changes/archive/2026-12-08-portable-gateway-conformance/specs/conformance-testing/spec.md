## ADDED Requirements

### Requirement: Portable isolated Gateway replay

Gateway conformance SHALL use the same fixture and comparison workflow on native Linux Docker and macOS Docker Desktop. Grafana and replay SHALL share a run-owned internal Docker network. No test container SHALL publish a port or receive a Docker control socket. Host access to Grafana SHALL be loopback-only. The test SHALL NOT require live provider credentials or send model requests to live providers.

#### Scenario: Same offline command across Docker hosts
- **WHEN** either host runs ordinary and signed Bedrock streaming fixtures
- **THEN** both public clients use the same fixture inputs and direct expectations
- **AND** Bedrock replay still validates the regional scoped signature and dummy session credentials over verified TLS

#### Scenario: Standalone and combined selection
- **WHEN** either Gateway command selects ProviderWire rows
- **THEN** it passes the selected rows to the same packaged Grafana runtime and honors the same platform selection
- **AND** the combined command keeps inbound replay and its race-enabled test host independent

### Requirement: Gateway matrix attributes the mounted backend

Reports SHALL identify the actual Grafana image digest and Linux platform, corresponding mounted plugin executable and digest, plugin source revision and backend module inventory, client versions, registered upstream baseline, and every stack boot.

#### Scenario: Image platform differs from the host
- **WHEN** the selected Grafana image architecture differs from the orchestrating host architecture
- **THEN** the harness identifies and validates the packaged Linux backend for the selected image architecture
- **AND** it fails before client invocation if the corresponding backend is missing or mismatched

## MODIFIED Requirements

### Requirement: Gateway replay runs the plugin package in one Grafana stack

Gateway conformance SHALL target the candidate plugin package loaded by one Grafana instance at the pinned plugin end-to-end image and reached at the Grafana App Platform route with a service account token. Plugin settings SHALL use the plugin's Grafana settings section and the repository's development feature toggles. The harness SHALL disable plugin preinstallation and update checks and SHALL NOT import the gateway implementation into reusable SDK or conformance modules.

#### Scenario: Offline plugin execution
- **WHEN** gateway conformance runs without provider credentials
- **THEN** clients call the plugin route through Grafana and the plugin calls only configured replay backends for model operations
- **AND** production provider conversion and ProviderWire handling execute without fabricated provider input files

#### Scenario: Plugin uses the same-revision package
- **WHEN** the harness runs without an explicit plugin directory
- **THEN** it builds the plugin package from the checkout with the repository's plugin build task
- **AND** the report records the package source revision and the backend's module inventory

#### Scenario: One stack serves every row
- **WHEN** the full matrix runs
- **THEN** a single Grafana stack serves all admitted rows after at most one boot per rejected provider type
- **AND** the catalog has one provider instance and replay server per provider type and one public model per provider and backend model, so its size does not grow with the number of fixtures

#### Scenario: Catalog mirrors the direct provider setup
- **WHEN** the harness generates the gateway catalog
- **THEN** each provider instance enables the provider settings the direct baseline uses to construct that provider, such as structured outputs for the OpenAI-compatible provider
- **AND** each public model admits exactly the union of Anthropic server-side fallback models and container skills that its fixtures request, and nothing else
