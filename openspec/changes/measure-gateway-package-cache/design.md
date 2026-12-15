## Context

A Go build cache is not a candidate package. Go resolves compatible build objects by inputs; a fresh artifact still needs to be built and verified. The Actions cache service also distinguishes archives by a version derived in part from the exact restore path, so a restore to a second path cannot address the existing plugin archive.

## Decisions

- Keep one serial Gateway job plus independent direct conformance. Both arms verify exact plugin seed availability without downloading it, restore exact native/module inputs, and expire local Go test-result records after restore. The treatment alone downloads the plugin archive at the writer path and uses an atomic same-filesystem rename to a job-owned directory before the native restore.
- Build the same dual-architecture package once per arm. Only the package subprocess uses the treatment cache. Keep the candidate worktree clean, reject any pre-existing dist, measure package build separately from replay, and attest both final backends and candidate VCS. Validate the loaded amd64 digest against the fresh build. Inbound still requires both race builds, all mounted turns and their native evidence.
- Preserve the exact row inventory with body-free, atomically published indices and fail-closed aggregate checks. The trial records the exact matched seed or no plugin seed, not a claim that every compiled object was reused.

## Failure and stop policy

A missing or nonexact seed, unsafe path, wrong revision or incomplete lane invalidates the trial. A later production optimization would retain an ordinary native build on a safe miss, never a stale packaged artifact; it is not part of this comparison. Use only one matched pair as a low-cost screen. No rollout/p90 claim follows from a single matched pair.
