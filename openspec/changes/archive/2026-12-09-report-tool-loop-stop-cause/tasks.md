# Tasks

## 1. Core stop causes

- [x] 1.1 Add upstream-derived stop-cause and cancellation regression tests; record the failing baseline run.
- [x] 1.2 Add typed stop-cause API, classification, cancellation handling and godoc; verify stream, generate, Agent, callback and UI invariance tests pass.

## 2. Integration verification

- [x] 2.1 Run root tests with race detection, vet, focused lint, parity-check, cross-language integration and OpenSpec validation; record all results and limits.
- [x] 2.2 Review the final implementation against the pinned upstream precedence and every delta scenario; verify the diff and task completion.

## Workflow follow-up

- Sync the delta and archive the change; validate the resulting main spec and archived files.
- Reconfirm main, issue ownership and competing work before signed commit, branch push and draft PR publication.

## Verification record

- Reference: ai 7.1.1, vercel/ai 768cd3ac4d4940cfe989a32d48dd3701d2ab835e; initial Go base ace49f07a67e3ea49971e0b228ce4cd4294ebbe6.
- Red: with only additive API scaffolding, the stop-cause matrix reported empty values, the accessor missed abort errors, and cancellation in the final step callback still emitted a normal finish.
- Green: root `go test -race ./...`, `go vet ./...`, and `golangci-lint run ./...` passed.
- `AI_SDK_UPSTREAM_ROOT=<checkout of pinned tags> mise run parity-check` passed. The first run identified the missing default upstream checkout; fetched the exact public tags and reran successfully. No fixture inputs or existing snapshots changed.
- `mise run test-integration` passed: 248 Vitest tests in 49 files, testserver Go tests, and 136 Gateway command tests. The new schema-parsed UI scenario checks retained text and abort after the last step callback, and normal finish without a stoppedBy field.
- `mise run lint-docs`, strict change validation, and `git diff --check` passed.
- Verification: all four tracked tasks and all three added requirements have implementation and scenario evidence. Classification follows upstream precedence; cancellation returns an empty cause plus the recorded error. Go callbacks retain the established OnFinish name. No unresolved design decisions or missing delta scenarios.
- Evidence limit: synthetic core scenarios and existing conformance fixtures, with no new live provider recording. Steering and deferred provider continuation remain outside this change.

- Publication resume: advanced cleanly to main 460cf91f07b032e4cce34e3e6df88ee2ebc8ed91 (only CI workflow dependency changes). Repeated root race tests, vet, lint and the two stopped-by cross-language scenarios successfully.
