# registry-provider-middleware Specification

## Purpose

TBD - created by archiving change registry-wrap-provider. Update Purpose after archive.

## Requirements

### Requirement: WrapProvider wraps resolved language models

`registry.WrapProvider` SHALL wrap each language model the provider resolves with the middleware, in order, and SHALL return resolution errors unchanged.

#### Scenario: Composition with a registry

- **WHEN** a wrapped provider is registered in a registry with language model middleware
- **THEN** the provider middleware SHALL run inside the registry middleware
