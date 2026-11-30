## ADDED Requirements

### Requirement: Cloud delivery is separate from source CI
This repository SHALL NOT publish Gateway packages to Grafana Cloud catalogs or request Cloud environment version pins.

#### Scenario: Public source workflows run
- **WHEN** a pull request, push to `main` or Gateway tag runs source CI
- **THEN** source and plugin validation SHALL run according to the packaging policy
- **AND** this repository SHALL NOT publish a Cloud catalog version or request a Cloud version pin

## REMOVED Requirements

### Requirement: Dev catalog publication on main pushes

### Requirement: Traceable publication version

### Requirement: Dev-only Grafana Cloud scope

### Requirement: Shared workflow validation before publication

### Requirement: Ordered publication

### Requirement: Publication documentation

### Requirement: Dev version pin request

### Requirement: Manual ops promotion

### Requirement: Ops promotion scope

### Requirement: Ops promotion gate

### Requirement: Ops version pin request

### Requirement: Reviewed ops pin
