## Why

`main` should land only changes that were tested against its real tip, including Renovate automerges and whole native stacks. A GitHub merge queue provides that, but it waits for every required check to report on a temporary merge group commit. A workflow that does not trigger on `merge_group` never reports, and the queue stalls until its check timeout.

## What Changes

- Trigger every workflow that reports a required check on `merge_group`, with unchanged check names.
- Run the full source path on a merge group: the narrative-only fast path remains pull-request-only.
- Validate pull request metadata (title, OpenSpec status, release readiness) on the pull request, and report success on the merge group without re-validation.
- Keep release, publication and cache-writing jobs on pushes to `main`.

## Capabilities

### Modified Capabilities

- `candidate-source-ci`: Required checks report on merge queue groups.

## Impact

Build & Test, Conventional commits, OpenSpec and Release readiness workflows, CI structure tests and contributor documentation. No change to required check names, branch protection, release authorization or publication gates; enabling the queue remains a repository settings change.
