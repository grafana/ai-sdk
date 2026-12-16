# Tasks

## 1. Interruption and evidence

- [x] 1.1 Add focused HTTP and frame tests for clean EOF with partial output, completed calls, error and explicit completion. Confirm the EOF regressions fail before the fix.
- [x] 1.2 Emit interrupted finishes in both adapters while retaining error handling, completion mapping and unfinished block semantics.
- [x] 1.3 Verify that the provider cutoff reaches the pinned TypeScript UI parser without local execution or continuation.
- [x] 1.4 Keep the native Gateway upstream-failure representation for valid interruptions without weakening rejection of invalid output or bypassing inspection.
- [x] 1.5 Verify open- and closed-block cutoffs, malformed finishes, and inspection denial for the mounted Responses codec.
- [x] 1.6 Update the baseline's accepted deviations and run provider, integration and parity checks.
- [x] 1.7 Sync and validate the maintained specs.
