# Proposal

## Why

The Gateway plugin CI job runs browser and host tests serially after the package is ready. Several ordinary runs spent 238–300 seconds in browser tests alone, and eligible main pushes added 132–193 seconds of host tests.

## What Changes

- Test the verified candidate package in parallel browser shards, with the serial middleware lifecycle suite isolated from the ordinary shards.
- Run the main-only plugin host tests independently of the browser shards.
- Keep the existing required checks, failure reports, and package validation and promotion gates.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: require the full browser suite across the independent shards and preserve promotion gates on eligible main pushes.

## Impact

GitHub Actions, the Gateway Playwright runner, and CI workflow tests. No product, wire-format, or release changes. Part of [#1358](https://github.com/grafana/ai-sdk/issues/1358), stacked on [#1362](https://github.com/grafana/ai-sdk/pull/1362).
