# gateway-plugin-publication Specification

## Purpose

Publish validated Gateway app plugin packages to a plugin catalog, so Grafana Cloud environments can install a traceable version of the plugin built from a known commit.

## Requirements

### Requirement: Cloud delivery is separate from source CI
This repository SHALL NOT publish Gateway packages to Grafana Cloud catalogs or request Cloud environment version pins.

#### Scenario: Public source workflows run
- **WHEN** a pull request, push to `main` or Gateway tag runs source CI
- **THEN** source and plugin validation SHALL run according to the packaging policy
- **AND** this repository SHALL NOT publish a Cloud catalog version or request a Cloud version pin
