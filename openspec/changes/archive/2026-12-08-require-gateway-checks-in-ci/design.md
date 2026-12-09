# Design

## Aggregate dependencies

`ci` already is a required check, so extending its `needs` closes the gap without a ruleset change. It depends on the plugin build and test job and the full Gateway source test job directly rather than on the plugin-validation job:

- On pull requests plugin validation only repeats the success check of those two jobs, so depending on them is equivalent for merge gating.
- On `main` pushes plugin validation additionally downloads and re-uploads the validated artifact. Depending on it would let post-merge artifact transfer failures turn `ci` red and would make `ci` wait for them, although that step gates publication, not merging. The existing structural test keeps source checks independent of that artifact gate.
- Both jobs run with `!cancelled()` and report success without source work for narrative-only pull requests, so `ci` keeps succeeding there. `ci` still runs with `always()` and requires every result to be exactly `success`; skipped, cancelled and failed results fail it.

## Other jobs

The remaining jobs outside `ci` are already required checks by name (`race`, `docs-lint`, `module-resolution`, `parity-baseline`, `integration-test`, `conformance-test`, the OpenSpec `Validate Changes`, the conventional-commits `check` and `release-readiness`). The classification job `changes` fails closed: its failure sends every worker down the full source path. Publication and release workflows run after merge.

## Renovate

Package rules apply in order and later rules win. The toolchain rule follows the generic devDependencies rule that enables automerge, so it overrides automerge and the group name for major updates of those packages only. It is limited to `ai-gateway/package.json`: the test workspaces legitimately use a newer TypeScript than the Gateway frontend, whose lint toolchain does not support it yet. Minor and patch updates keep their existing grouping and automerge.

## Release coupling

Library release authorization requires a successful `ci` job at the squash commit, so a failed or cancelled plugin build and test job or Gateway source test job on a `main` push now also blocks library authorization at that commit. Plugin validation and catalog results keep not blocking it. A plugin break on `main` should be loud, and pull request gating makes it rare.
