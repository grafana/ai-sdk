## MODIFIED Requirements

### Requirement: AGPL Gateway repository boundary

The ProviderWire V4 production schema and contract workspace SHALL live under
`ai-gateway/`. That directory SHALL be the separate Go module
`github.com/grafana/ai-sdk/ai-gateway` and SHALL be licensed under AGPL-3.0-only.
Reusable SDK files outside `ai-gateway/` SHALL remain under the root Apache-2.0 license.

#### Scenario: Gateway artifacts use the Gateway module

- **WHEN** the ProviderWire V4 schema and contract workspace are inspected
- **THEN** they SHALL reside under `ai-gateway/`
- **AND** `ai-gateway/go.mod` SHALL declare `github.com/grafana/ai-sdk/ai-gateway`
- **AND** the nearest license SHALL be AGPL-3.0-only

#### Scenario: SDK modules remain independent

- **WHEN** module-boundary verification runs
- **THEN** no Go source or module in this repository outside `ai-gateway/` SHALL import, require, or replace the Gateway module
- **AND** SDK module build graphs SHALL exclude it
- **AND** the root SDK SHALL build and test with `GOWORK=off`

#### Scenario: Explicit integration workspace does not cross the boundary

- **WHEN** a coordinated source test or Gateway plugin backend build resolves local SDK source through the replacements in `ai-gateway/go.mod`
- **THEN** no SDK module SHALL gain a requirement or replacement of Gateway
- **AND** reverse SDK-to-Gateway references SHALL still fail module-boundary verification

#### Scenario: Image release is not module support

- **WHEN** a Gateway plugin version is built or published through the catalog workflow
- **THEN** its version SHALL NOT stand in for a consumable Go module tag

#### Scenario: A downstream distribution uses a module tag

- **WHEN** a distribution outside this repository imports the released Gateway backend
- **THEN** the module tag SHALL identify a consumable Go version, not a plugin package
- **AND** the tag SHALL NOT imply a standalone `go install` command or a stable implementation-package API

### Requirement: One-way Gateway module dependencies

Gateway code MAY import SDK modules, which it resolves in this repository through
local replacements. No Go source or module in this repository outside `ai-gateway/`
SHALL import, require, or replace the Gateway module. The Gateway module SHALL
remain absent from SDK module graphs, and the root SDK SHALL build and test with
`GOWORK=off`.

#### Scenario: One-way Gateway module dependencies

- **WHEN** root SDK verification runs with `GOWORK=off`
- **THEN** Gateway SHALL remain outside the root module graph and no source or module in this repository outside `ai-gateway/` SHALL import, require, or replace it
