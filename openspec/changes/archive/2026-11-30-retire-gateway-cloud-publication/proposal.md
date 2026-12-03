## Why

Cloud delivery and the public Gateway source have separate release needs. Once Cloud delivery has moved, leaving the original catalog and deployment writers in this repository risks conflicting publications and version pins.

## What Changes

- Retire this repository's dev catalog publisher and manual ops promoter once their replacements have been verified.
- Remove the tooling, tests and documentation specific to those workflows.
- Keep source CI, the public source build, validated workflow artifacts, and the independent release paths unchanged.

## Capabilities

### Modified Capabilities

- `gateway-plugin-publication`: Define the boundary between public source builds and Cloud delivery.
- `gateway-plugin-packaging`: Keep package validation and artifact retention independent of Cloud delivery.
- `multi-module-release-management`: Remove the catalog reference without changing Go module release activation.

## Impact

Repository Actions and maintainer documentation change. Plugin identity, packaging, frontend, runtime behavior, Go module release readiness and verification do not.
