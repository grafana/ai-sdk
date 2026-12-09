## Context

Dev publication runs on a push to `main`. A maintainer dispatches ops publication for a specific SHA, but the ops run's head SHA identifies the workflow revision, not the SHA it publishes.

This is a Grafana plugin release workflow. The registered Vercel AI SDK baseline has no corresponding catalog publication contract; provider and frontend parity are unaffected.

## Goals / Non-Goals

- Promote the exact source-checked, ops-published commit to the production catalog, retaining its commit-suffixed version.
- Leave deployment scheduling, version pins and repository configuration outside the publish workflow.

## Decisions

- Put the full input SHA in the ops run name. The shared gate checks the exact name, canonical workflow identity, branch, event and successful catalog job from the latest matching run attempt. It checks source CI independently on the selected commit. Dev and ops keep their existing evidence requirements.
- Dispatch the pinned shared CD workflow with `environment: prod` and the gated SHA as its build ref and version suffix. The shared workflow requires the ref to match a release regex. Use a full-SHA regex, relying on the preceding gate to establish main-push and ops evidence.
- The shared workflow substitutes the commit suffix into the package version but leaves the dispatch SHA in the build environment. When building in CI, verify the full commit suffix in the built plugin metadata matches checkout HEAD before stamping `SOURCE_REVISION`; fail before signing if they differ.
- The pinned workflow's prod target also calls the dev and ops catalogs, tolerating version conflicts in those two catalogs. Its `prod-targets-all` input controls deployment, not the actual catalog matrix. The prod-canary target publishes a pending version, so it is not a substitute for production publication.
- Disable Argo, GitHub releases and documentation publishing. Use the production publish summary as the handoff for a separate, reviewed production-wave rollout that keeps existing dev and ops pins.

## Risks / Trade-offs

- Old ops dispatches lack the input SHA in the run name. Production also verifies that the selected revision has the production workflow, which first ships with the required packaging support. Use a fresh commit published to dev and then ops after the change lands, rather than trusting a dispatch head or replaying a historical version.
- Matching the required release regex also updates the shared workflow's latest release artifact alias, in addition to its versioned artifact upload. This does not change deployment pins.
- The gate checks workflow evidence, not whether an ops deployment has merged or is healthy. A maintainer verifies that before starting production rollout.
