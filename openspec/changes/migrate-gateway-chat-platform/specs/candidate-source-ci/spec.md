## MODIFIED Requirements

### Requirement: Candidate Gateway command contracts have one required execution owner

The required `race` check SHALL run the full mounted inbound lane against candidate Gateway and host executables built with the Go race detector. This ownership SHALL preserve the remaining short, full and race Gateway coverage, and SHALL NOT replace ProviderWire or other integration and plugin validation.

#### Scenario: Same candidate binaries across client suites

- **WHEN** source validation runs the mounted inbound lane
- **THEN** the rows SHALL share one ordinary Gateway and host build from the candidate's local module graph, with isolated client processes and fixtures
- **AND** stored-catalog scenarios SHALL use a distinct race-enabled, test-only Gateway build with the same host
- **AND** a failed contract assertion, reported race, missing execution or invalid full-inbound report SHALL prevent required source success and Gateway publication
