## 1. Prepare and validate the shared Go module candidate

- [x] 1.1 Remove Gateway's separate PR and plugin-version overrides; update configuration checks to enforce the shared module contract.
- [x] 1.2 Wire `libraries-and-gateway` through workflow, preparation and readiness. Reuse the requirement rewrite for `ai-gateway/go.mod` without altering local replacements or the allowed release footprint.
- [x] 1.3 Exercise the offline pinned preview and verify the shared branch, Gateway notes/manifest entry, rewritten requirements, and unchanged replacements.

## 2. Authorize, publish and verify the module

- [x] 2.1 Select Gateway only in the opted-in release mode. Reuse the exact-squash and dependency gates with Gateway source evidence. Test library independence, prerequisite ordering, and pending mixed-PR recovery with the existing mocked transports.
- [x] 2.2 Extend the existing public-proxy verification job with a fresh external Gateway importer and replace-free build/tests of the downloaded version. Add regressions without creating real tags.
- [x] 2.3 Remove the module tag's plugin artifact CI path. Retain PR/main plugin validation, the dev/ops publication gate and the one-way module boundary.

## 3. Document and verify before handoff

- [x] 3.1 Update release and contributor runbooks with the activation owner, exact variable change, normal push trigger, rollback, and live verification limit.
- [x] 3.2 Run the release tooling and config tests, read-only/offline preview, docs lint and `scripts/module-policy.sh boundary`; review, fix and rerun affected checks.
- [x] 3.3 Sync the specs and verify the changes against the approved deltas.
