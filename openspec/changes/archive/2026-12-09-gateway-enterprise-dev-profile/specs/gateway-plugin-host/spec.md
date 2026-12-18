## ADDED Requirements

### Requirement: Opt-in local Enterprise host
The local Gateway development environment SHALL offer an explicit Grafana Enterprise option. Default local development and browser tests SHALL continue to use Grafana OSS.

#### Scenario: Developer opts in to Enterprise
- **WHEN** the developer runs the Enterprise task with a local Enterprise license supplied through the environment
- **THEN** the task SHALL pass the license and the exact root URL from its subject to Grafana without printing either value
- **AND** Grafana SHALL load the Gateway plugin with managed service accounts enabled

#### Scenario: Developer runs the Enterprise task without a license
- **WHEN** the developer runs the Enterprise task without a license in the environment
- **THEN** the task SHALL report the missing license and exit without starting Grafana
