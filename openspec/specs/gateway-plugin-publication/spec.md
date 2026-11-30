# gateway-plugin-publication Specification

## Purpose

Separate public Gateway source validation and packaging from Grafana Cloud catalog publication and deployment pinning.

## Requirements

### Requirement: Cloud delivery is separate from source CI
This repository SHALL NOT publish Gateway packages to Grafana Cloud catalogs or request Cloud environment version pins.

#### Scenario: Public source workflows run
- **WHEN** a pull request, push to `main` or Gateway tag runs source CI
- **THEN** source and plugin validation SHALL run according to the packaging policy
- **AND** this repository SHALL NOT publish a Cloud catalog version or request a Cloud version pin
