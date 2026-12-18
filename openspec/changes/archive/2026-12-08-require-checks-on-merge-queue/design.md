## Context

A merge group is a temporary `gh-readonly-queue/main/...` branch containing the current tip and the queued entries ahead. `merge_group` runs have no pull request payload, and `push` workflows filtered to `main` do not run for the branch. The `license/cla` status comes from the CLA assistant app, which acknowledges merge groups itself. Organization required workflows already trigger on `merge_group`.

## Decisions

### Source checks run unconditionally on a merge group

The classifier only inspects `pull_request` events, so a merge group reports `docs_only=false` and every worker takes the source path. Skipping source work for a narrative-only entry would make its result depend on the queue's grouping strategy, so a merge group never takes the fast path.

### Metadata checks validate the pull request

The title, OpenSpec and release-readiness checks read pull request metadata that a merge group does not carry. They keep their pull request validation, which the queue requires before admitting an entry, and report success on a merge group. Release readiness does not cover the squash parent on a merge group: post-merge authorization re-verifies the merged commit, so a release pull request is queued alone.

### Main-only jobs stay main-only

Cache saves, candidate plugin archives, plugin test host suites, release and publication are guarded by `push` to `main` and are not triggered by queue branches.

## Risks

- A required check that stops reporting on a merge group stalls queue entries until the status check timeout. A structure test requires every required-check workflow to trigger on `merge_group`.
- Narrative-only entries wait for the full source path in the queue.
