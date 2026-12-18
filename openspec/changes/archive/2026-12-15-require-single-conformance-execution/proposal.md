# Proposal

## Why

The direct and Gateway conformance jobs independently typecheck the same tools and run the same tagged Go suite. Both jobs already feed a single required check, so repeating that work is not needed for coverage.

## What Changes

- Give the shared conformance checks one execution owner in required CI.
- Keep the Gateway TypeScript harness and the Vertex, packaged and recorded inbound checks in the Gateway job. Keep standalone developer tasks unchanged.
- Keep the existing parallel jobs and fail-closed aggregate. Caches, test selection and release policy are out of scope.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: require one execution of shared conformance checks, without weakening the Gateway-specific checks or aggregate.

## Impact

Only candidate-source CI wiring and its workflow regression checks. No SDK, provider, fixture, or dependency changes.
