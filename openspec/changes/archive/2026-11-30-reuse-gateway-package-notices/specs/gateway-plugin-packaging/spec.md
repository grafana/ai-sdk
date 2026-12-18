# Spec Delta

## ADDED Requirements

### Requirement: Notices for a custom Gateway distribution

A custom Gateway distribution SHALL be able to use the Gateway notice packager on a built plugin package and its frontend build workspace from a specified upstream source revision. The helper SHALL NOT build or publish the package or manage its overall source provenance.

#### Scenario: Custom Go command

- **WHEN** the built package contains custom Linux amd64 and arm64 backends
- **THEN** each backend inventory SHALL reflect the dependencies recorded in that binary, with their license and notice files
- **AND** the inventory SHALL exclude the custom command's main module and attribute local upstream modules to the specified upstream revision

#### Scenario: Frontend bundled from a pnpm workspace

- **WHEN** the built frontend's source maps reference installed packages, including pnpm virtual-store paths
- **THEN** the frontend inventory SHALL include those package versions and their license and notice files, rather than substitute a different installed version by name

#### Scenario: Shipped plugin

- **WHEN** the notice packager is invoked without distribution options for the shipped plugin
- **THEN** it SHALL retain the existing license layout and source-revision behavior
