# Proposal

## Why

The required `ci` check aggregates only `build-test` and `lint`. The Gateway plugin build and test job and the full Gateway source test job are not required checks, so a change that breaks them can merge to `main` while every required check is green.

## What Changes

- Make the required `ci` check also require the Gateway plugin build and test job and the full Gateway source test job, without changing any required check identity or the repository ruleset.
- Keep `ci` independent of the plugin-validation job that promotes the validated artifact after a `main` push.
- Group major updates of the Gateway frontend TypeScript and ESLint toolchain into one Renovate pull request that is not automerged, so packages that must move together cannot break `main` through an automerged partial update.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `candidate-source-ci`: The required `ci` check covers the Gateway plugin and source test jobs.

## Impact

Build & Test workflow aggregate job, its structural workflow test, contributor documentation and Renovate configuration. No change to job commands, caches, publication gates, release authorization, required check names or the ruleset.
