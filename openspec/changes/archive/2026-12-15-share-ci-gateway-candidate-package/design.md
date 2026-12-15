# CI Gateway candidate package design

## Context

The plugin tests and packaged ProviderWire replay each build the same candidate plugin today. Consuming the existing plugin artifact would make replay wait for Playwright and the command-test host suites. This change implements the single-package phase of the Gateway compatibility testing plan, after the separate single-execution change.

The ProviderWire comparator remains `@ai-sdk/gateway` 4.0.163 and `ai` 7.1.1 at upstream `768cd3ac`, as registered in `test/conformance/upstream.yaml`. The same client generation and streaming paths, fixture inputs, checks, and expected reports remain; only CI package provenance and scheduling change.

## Decisions

- One dedicated producer starts after the docs classifier. It verifies clean candidate source, checks the generated manifest, runs the existing dual-architecture build and package validator, saves the existing plugin Go seed only under the existing canonical-main guard, and hands off one short-lived archive.
- The artifact ID comes from the producer in this workflow; consumers verify the digest, run, attempt and commit in fresh staging. The frontend, licensing and both executable backends travel together. The wire harness checks its mounted copy before selecting the backend. Missing or mismatched evidence never builds a replacement in CI. A rerun that needs the package from an earlier attempt must rerun all jobs.
- The existing plugin build check runs frontend and browser checks against the staged package. Canonical main command-host suites do not consume it, so they run in the existing Gateway source job. Final validated retention still needs both jobs and still has no token privileges.
- The independent Direct job runs the unique TypeScript harness and Vertex witness after dependency setup, regardless of a preceding assertion failing. It keeps its direct test summary and distinct results for the three checks. Packaged and inbound replay keep their own runner, reports and build modes. Losing that preflight overlap would lengthen cold PRs and queue groups.

## Risks

The extra job and archive introduce dispatch and transfer latency. The critical path varies by cache and event: both build/transfer and all aggregate endpoints matter. Existing run timings support a projected win, not a hosted measurement. No test result is cached and no cross-run or release artifact dependency is introduced.
