# Design

## Context

In three ordinary PR runs (50329825356, 50330663582, 50333938627), the unsharded browser step took 238–243 seconds; main run 50317555486 took 300 seconds. About 52–54 seconds was outside the test invocation. The serial middleware tests include successive waits for the packaged plugin's 60-second tenant cache. This CI-only change does not alter the registered upstream behavior (`ai` 7.1.5, `@ai-sdk/react` 4.0.201) or parity evidence.

## Goals / Non-Goals

Shorten ordinary browser runs while preserving coverage, required check names, and artifact promotion. Do not change plugin runtime settings or rebuild the package in consumers. [#1363](https://github.com/grafana/ai-sdk/issues/1363) tracks shortening the middleware waits separately.

## Decisions

- Use three Playwright shards for ordinary cases and one isolated lane for the tagged serial middleware suite. Keep Playwright's authentication setup and the same Grafana stack and log checks on every lane. Upload each failed lane's HTML report under its own name.
- Restore the package in each browser job through the package artifact's name and digest. Leave the frontend job independent. Move the protocol host suites to an eligible-main-only job that uses the separate verified helper artifact when ready and builds just the host test helpers locally otherwise.
- Keep the existing plugin build/test result as the aggregate and package validation owner. Require the frontend and all browser jobs for source selection and the host job on eligible main pushes before retaining the candidate. The existing plugin-validation job still gates promotion on the plugin and Gateway source results.

## Risks / Trade-offs

Each shard starts and stops its own Grafana stack. The serial middleware lane still pays production cache refresh waits; sharding does not shorten that lane.
