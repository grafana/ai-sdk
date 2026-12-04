# Tasks

## 1. Recording

- [x] 1.1 Add `RecordingOptions.CancelStopReason` and apply it to stream context end before a finish, stream open and generate failures with the cancellation error, keeping provider errors observed before the cancellation and containing classifier panics; verify with `TestRecordingMiddleware_CancelStopReason` in `middleware/agentobservability`.
- [x] 1.2 Document the option in the package godoc and `docs/middleware/agent-observability.md`; verify `mise run lint-docs`.

## 2. Integration checks

- [x] 2.1 Run `mise run fmt`, `vet`, `lint`, the module tests and `openspec validate record-cancel-stop-reason --strict`; verify all pass.
