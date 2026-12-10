## Decisions

- Select once and carry the typed row through to the returned result and optional report callback. Standalone fixture/client IDs and selectors do not change. A caller may attach its own identity without altering the ProviderWire ID.
- Run each row in order. Count only a successful spawn of the SDK client operation, not build, setup, replay, or comparison subprocesses. A row with no spawn is not executed unless ProviderWire confirms a provider configuration rejection. Finalize the outcome before writing row evidence; retain the first failure stage and later diagnostics.
- Keep ProviderWire replay sessions, admission, native request capture and comparisons with the existing ProviderWire adapter. Keep one packaged Grafana stack and its existing recovery behavior.
- Report evidence-write failures rather than linking unavailable evidence. Treat aggregate persistence, startup, and cleanup errors as run failures; do not convert real completed invocations into skips. Keep standalone progress explicitly incomplete until the final report is saved.

## Verification

Use the existing offline Anthropic two-exchange fixture and both clients in the platform test host. Verify the unchanged comparator rejects changes to the tool-result ID, request count, or SDK output. The existing hosted full matrix remains the packaged-Grafana proof.
