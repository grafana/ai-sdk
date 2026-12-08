## Implementation

- [x] Trigger the Build & Test, Conventional commits, OpenSpec and Release readiness workflows on `merge_group`; report pull request metadata checks without re-validation on a merge group.
- [x] Keep merge groups on the full source path, and keep release, publication and cache-writing jobs on `main` pushes.
- [x] Cover the triggers, the pull-request-only steps and the main-only guards in the workflow structure tests and the classifier tests.
- [x] Describe the merge queue in the contributor documentation and its squash-only requirement in the release runbook.
