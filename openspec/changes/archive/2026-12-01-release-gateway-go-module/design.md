## Context

`RELEASE_LIBRARY_MODE=libraries` is already live. The pinned release-please builder uses one shared PR for libraries; the Gateway exception also updates the plugin's `package.json`. `requirements.mjs` already visits every tracked `go.mod`, including Gateway. The registered upstream `@ai-sdk/gateway@4.0.156` (`0411a13df36b20bf6c67c82c1056e99d0e48257b`) publishes a consumable npm package with first-party workspace dependencies. This change uses Go tags and explicit module requirements instead, with no API, protocol or fixture changes.

## Decisions

1. **One release pipeline and one activation value.** Require `RELEASE_MODE=all` in the main-push workflow and write CLI; an exact first-step check prevents wrong-case values from reaching App-token minting. Include every registered component, with no root bootstrap or Gateway-only selection. Remove Gateway's `separate-pull-requests` and `extra-files` overrides. Keep independent versions, ordinary path attribution, the shared branch, the generated-file allowlist and first-party requirement rewriting. Readiness validates the same generated content regardless of mode; it grants no write permission. Use each merge parent's config for authorization so pending library candidates survive the cutover.
2. **Publish Gateway as a module, not a plugin.** Authenticate and verify Gateway like other modules, including the existing `Test AI Gateway source` job at its squash revision, not plugin validation or catalog delivery. The bounded publisher already orders co-released dependencies and isolates failures. Keep `gateway-publication-gate.mjs` and its job list for the live dev and ops plugin workflows that call it. Remove the Gateway module tag trigger and tag-specific plugin artifact paths from `ci.yml`; PR and main plugin CI and catalog workflows continue unchanged.
3. **Verify the exact published version, read-only.** Extend the existing `release-verification.yml` and public-proxy wait/consumer harness to accept Gateway tags. From a fresh external module, import `pkg/gateway` and verify the exact Gateway version is selected with no replacements. Then copy its proxy-downloaded source to a writable temporary directory, remove all `replace` directives from that copy, and explicitly build and run credential-free Go tests with `GOWORK=off`. Use the existing short test path (no plugin or cross-language integration suite). Neither check uses workspace source or rewrites the tag. There is no new pre-merge prerequisite freshness check. This is the backstop for incompatibilities hidden by local replacements; a failure requires a fix-forward release.

## Activation and recovery

- Release owners create `RELEASE_MODE=all` before merging while keeping the existing variable unchanged. Current main ignores the new variable; the merge push uses it. After merge, delete `RELEASE_LIBRARY_MODE`. Keep `RELEASE_TAG_RULESET`, rulesets and App permissions unchanged.
- Set `RELEASE_MODE` to anything other than `all` to stop future release jobs for all modules. It does not cancel running jobs or undo writes. Recover with the same bounded retries; never move or delete a published tag. Live Gateway proxy proof follows the first publication.

## Decisions Reviewed

| Decision | Options | Recommendation |
| --- | --- | --- |
| What remains of the plugin application release contract? | Reuse module tags and generated versions for plugin artifacts; or keep only the independent PR/main and dev/ops flows. | Keep the existing gate for dev/ops, remove plugin version writes and tag-triggered plugin artifact jobs from module releasing. |
| How to verify published consumption? | Build only a replace-free module checkout; or also build a fresh external importer from the public proxy. | Do both via the existing release verification job: the importer proves dependency consumption and the temporary copy runs Gateway's tests. |
