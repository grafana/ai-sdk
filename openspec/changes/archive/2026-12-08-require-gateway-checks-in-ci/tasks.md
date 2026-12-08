# Tasks

## 1. Required aggregate

- [x] 1.1 Require the Gateway plugin build and test job and the full Gateway source test job in `ci`, and keep `ci` independent of artifact promotion.
- [x] 1.2 Update the structural workflow test to cover every success, failure, cancelled and skipped combination. Verify with `mise run test-ci-workflow`.
- [x] 1.3 Update the contributor documentation and the `candidate-source-ci` spec.

## 2. Renovate guard

- [x] 2.1 Group and withhold automerge for major updates of `typescript`, `eslint`, `@typescript-eslint/*`, `typescript-eslint` and `@stylistic/eslint-plugin` in `ai-gateway/package.json`. Verify with the Renovate configuration validator and the package rule resolution for each package and update type.
