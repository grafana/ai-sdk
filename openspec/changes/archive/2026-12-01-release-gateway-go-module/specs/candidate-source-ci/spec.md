## ADDED Requirements

### Requirement: CI cache independence

Non-tag cache hits, misses or partial caches SHALL NOT change source-check
selection, module or lockfile verification, or artifact provenance.

#### Scenario: Empty or partial dependency caches

- **WHEN** non-tag CI has an empty or partial Go module cache or pnpm download store
- **THEN** the same checks SHALL run with ordinary checked dependency resolution and frozen pnpm installs

## MODIFIED Requirements

### Requirement: Gateway publication checkout and plugin validation

Plugin validation SHALL run on pull requests and eligible main pushes. On an
eligible canonical main push, plugin validation SHALL use a fresh clean checkout,
verify HEAD equals the push SHA with standard Git cleanliness checks, build the
plugin backend from `ai-gateway/go.mod` with `GOWORK=off`, check generated manifest
consistency and run plugin package validation.

#### Scenario: Gateway publication checkout and plugin validation

- **WHEN** plugin validation runs for an eligible canonical main push
- **THEN** the clean push-SHA checkout SHALL build and validate the plugin package from same-revision source and retain it as the validated artifact

#### Scenario: Gateway Go module tag

- **WHEN** an `ai-gateway/vX.Y.Z` module tag is published
- **THEN** it SHALL NOT trigger a plugin package build or artifact upload

## REMOVED Requirements

### Requirement: Tag artifact validation bypasses CI caches

**Reason**: Gateway Go module tags no longer trigger Build & Test plugin artifact validation.
**Migration**: Module tags use separate read-only public-proxy verification. Main and pull request CI retain cache independence.
